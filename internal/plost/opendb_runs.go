package plost

import (
	"bufio"
	"cmp"
	"container/heap"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Bound the number of live merge buffers independently of the reader pool:
// a merge can outlive its SQL cursor. Always acquire before opening a cursor.
var nativeMergeSlots = make(chan struct{}, 2)

func nativeMergeSlot(ctx context.Context) (func(), error) {
	select {
	case nativeMergeSlots <- struct{}{}:
		return func() { <-nativeMergeSlots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Keep arbitrary imported keys distinct from binary-packed lowercase identifiers.
func nativeKey(s string) string {
	if len(s) == 32 || len(s) == 64 {
		var b [33]byte
		if n, e := hex.Decode(b[1:], []byte(s)); e == nil && !strings.ContainsAny(s, "ABCDEF") {
			return string(b[:1+n])
		}
	}
	if len(s) > 0 && s[0] <= 1 {
		return "\x01" + s
	}
	return s
}

type runItem struct {
	key, value string
	n          int64
}

func compareItem(a, b runItem) int {
	if c := cmp.Compare(a.key, b.key); c != 0 {
		return c
	}
	return cmp.Compare(a.value, b.value)
}

// Sort narrow records in bounded chunks. Collapse identical pairs before
// writing and again during the merge, including duplicates split across runs.
type nativeRuns struct {
	ctx                        context.Context
	root, dir                  string
	file                       *os.File
	limit, used, disk, written int64
	chunk                      []runItem
	offsets                    []int64
	checksums                  []uint32
	maxRecord, mergeBytes      int64
}

func (a *App) newNativeRuns(ctx context.Context) *nativeRuns {
	return &nativeRuns{ctx: ctx, root: a.cfg.DataDir, limit: min(nativeQueryBudget()/2, 16<<20), disk: 512 << 20}
}
func (r *nativeRuns) close() {
	if r.file != nil {
		r.file.Close()
	}
	if r.dir != "" {
		os.RemoveAll(r.dir)
	}
}
func (r *nativeRuns) add(key, value string) error { return r.addCount(key, value, 1) }
func (r *nativeRuns) addCount(key, value string, count int64) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if n := len(r.chunk); n > 0 && r.chunk[n-1].key == key && r.chunk[n-1].value == value {
		r.chunk[n-1].n += count
		return nil
	}
	size := int64(64 + len(key) + len(value))
	if size > r.limit {
		return errors.New("OpenDB report record exceeds memory budget")
	}
	if size+r.used > r.limit {
		if err := r.flush(); err != nil {
			return err
		}
	}
	r.maxRecord = max(r.maxRecord, size)
	r.used += size
	r.chunk = append(r.chunk, runItem{key, value, count})
	return nil
}

func (r *nativeRuns) flush() error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if len(r.offsets) >= 256 {
		return errors.New("OpenDB report merge fan-in exceeded")
	}
	if r.file == nil {
		dir, err := os.MkdirTemp(r.root, ".opendb-query-")
		if err != nil {
			return err
		}
		r.dir = dir
		r.file, err = os.OpenFile(filepath.Join(dir, "runs"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err != nil {
			return err
		}
	}
	// Reserve space for one current record from every sorted run.
	r.mergeBytes += r.maxRecord
	r.maxRecord = 0
	if r.mergeBytes > r.limit {
		return errors.New("OpenDB merge records exceed memory budget")
	}
	if free, total := diskUsage(r.dir); total > 0 && free < r.used+(128<<20) {
		return errors.New("insufficient free disk for OpenDB report")
	}
	slices.SortFunc(r.chunk, compareItem)
	checksum := crc32.NewIEEE()
	w := bufio.NewWriterSize(io.MultiWriter(r.file, checksum), 64<<10)
	r.offsets = append(r.offsets, r.written)
	var head [40]byte
	var lastKey string
	for i := 0; i < len(r.chunk); {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		row := r.chunk[i]
		i++
		for i < len(r.chunk) && compareItem(row, r.chunk[i]) == 0 {
			row.n += r.chunk[i].n
			i++
		}
		// Front-code sorted labels within a run only. The low bit says
		// whether a shared prefix follows the full decoded length.
		shared := 0
		if len(lastKey) >= 4 && len(row.key) >= 4 && lastKey[:4] == row.key[:4] {
			shared = 4
			for shared < min(len(lastKey), len(row.key)) && lastKey[shared] == row.key[shared] {
				shared++
			}
		}
		lastKey = row.key
		size := uint64(len(row.key)) << 1
		if shared > 0 {
			size |= 1
		}
		h := binary.AppendUvarint(head[:0], size)
		if shared > 0 {
			h = binary.AppendUvarint(h, uint64(shared))
		}
		h = binary.AppendUvarint(h, uint64(len(row.value)))
		h = binary.AppendUvarint(h, uint64(row.n))
		r.written += int64(len(h) + len(row.key) - shared + len(row.value))
		if r.written > r.disk {
			return errors.New("OpenDB report temporary disk budget exceeded")
		}
		if _, err := w.Write(h); err != nil {
			return err
		}
		if _, err := w.WriteString(row.key[shared:]); err != nil {
			return err
		}
		if _, err := w.WriteString(row.value); err != nil {
			return err
		}
	}
	clear(r.chunk)
	r.chunk = r.chunk[:0]
	r.used = 0
	if err := w.Flush(); err != nil {
		return err
	}
	r.checksums = append(r.checksums, checksum.Sum32())
	return nil
}

type mergeRun struct {
	checksum hash.Hash32
	expected uint32
	reader   *bufio.Reader
	item     runItem
	scratch  []byte
}
type mergeHeap []*mergeRun

func (h mergeHeap) Len() int           { return len(h) }
func (h mergeHeap) Less(i, j int) bool { return compareItem(h[i].item, h[j].item) < 0 }
func (h mergeHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *mergeHeap) Push(x any)        { *h = append(*h, x.(*mergeRun)) }
func (h *mergeHeap) Pop() any          { n := len(*h) - 1; v := (*h)[n]; (*h)[n] = nil; *h = (*h)[:n]; return v }

func (s *mergeRun) next() error {
	_, err := s.reader.Peek(1)
	if err == io.EOF && s.checksum.Sum32() != s.expected {
		return errors.New("OpenDB report run checksum mismatch")
	}
	if err != nil {
		return err
	}
	header, e1 := binary.ReadUvarint(s.reader)
	k := header >> 1
	var shared uint64
	if header&1 != 0 {
		shared, err = binary.ReadUvarint(s.reader)
		if err != nil || shared < 4 || shared > k || shared > uint64(len(s.item.key)) {
			return errors.New("invalid OpenDB report prefix")
		}
	}
	v, e2 := binary.ReadUvarint(s.reader)
	n, e3 := binary.ReadUvarint(s.reader)
	if e1 != nil || e2 != nil || e3 != nil || k > 16<<20 || v > 16<<20 || k+v > 16<<20 || int64(n) <= 0 {
		return errors.New("invalid OpenDB report run")
	}
	buf := s.scratch
	if int(k+v) > cap(buf) {
		buf = make([]byte, k+v)
		if len(buf) <= 4096 {
			s.scratch = buf
		}
	}
	buf = buf[:k+v]
	if shared > 0 {
		copy(buf[:shared], s.item.key[:shared])
	}
	if _, err = io.ReadFull(s.reader, buf[shared:]); err != nil {
		return io.ErrUnexpectedEOF
	}
	s.item = runItem{string(buf[:k]), string(buf[k:]), int64(n)}
	return nil
}
func (r *nativeRuns) each(emit func(runItem) error) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	var prev runItem
	push := func(x runItem) error {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if prev.n > 0 && compareItem(prev, x) == 0 {
			prev.n += x.n
			return nil
		}
		if prev.n > 0 {
			if err := emit(prev); err != nil {
				return err
			}
		}
		prev = x
		return nil
	}
	if r.file == nil {
		slices.SortFunc(r.chunk, compareItem)
		for _, x := range r.chunk {
			if err := push(x); err != nil {
				return err
			}
		}
	} else {
		if err := r.flush(); err != nil {
			return err
		}
		r.chunk = nil
		var h mergeHeap
		ends := append(r.offsets, r.written)
		for i, start := range r.offsets {
			check := crc32.NewIEEE()
			part := io.NewSectionReader(r.file, start, ends[i+1]-start)
			s := &mergeRun{reader: bufio.NewReaderSize(io.TeeReader(part, check), 16<<10), checksum: check, expected: r.checksums[i]}
			if err := s.next(); err != nil {
				return err
			}
			h = append(h, s)
		}
		heap.Init(&h)
		for len(h) > 0 {
			if err := push(h[0].item); err != nil {
				return err
			}
			if err := h[0].next(); err == io.EOF {
				heap.Pop(&h)
			} else if err != nil {
				return err
			} else {
				heap.Fix(&h, 0)
			}
		}
	}
	if prev.n > 0 {
		return emit(prev)
	}
	return r.ctx.Err()
}
