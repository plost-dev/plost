// Package opendblab is an experimental, single-owner append-only column store.
// It is deliberately not a general database and is not used by the Plost server.
package opendblab

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"sync"
)

const MaxBatch = 65536
const rowBytes = 42

var magic = []byte("OPENDB01")
var checksum = crc32.MakeTable(crc32.Castagnoli)
var ErrTornTail = errors.New("incomplete final frame")

type Event struct {
	ID               uint64
	Site             uint32
	At               int64
	Visitor, Session uint64
	Country          uint16
	Page             uint32
}
type block struct {
	data     []byte
	n        int
	min, max int64
}
type Store struct {
	mu               sync.RWMutex
	file             *os.File
	blocks           []block
	lastID           uint64
	closed, poisoned bool
}

// Create requires a new file. The caller must ensure a single owner process.
// No multi-process lock or power-loss guarantee is implemented in this lab.
func Create(path string) (*Store, error) {
	f, e := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return nil, e
	}
	if _, e = f.Write(magic); e == nil {
		e = f.Sync()
	}
	if e != nil {
		f.Close()
		return nil, e
	}
	return &Store{file: f}, nil
}

// Open validates every complete frame and refuses truncated/corrupt input.
// Recover can explicitly discard an incomplete final frame; a checksum failure
// is always an error, never silently discarded.
func Open(path string) (*Store, error)    { return open(path, false) }
func Recover(path string) (*Store, error) { return open(path, true) }
func open(path string, recoverTail bool) (*Store, error) {
	flags := os.O_RDONLY
	if recoverTail {
		flags = os.O_RDWR
	}
	f, e := os.OpenFile(path, flags, 0)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	header := make([]byte, 8)
	if _, e = io.ReadFull(f, header); e != nil {
		return nil, e
	}
	if !bytes.Equal(header, magic) {
		return nil, errors.New("invalid OpenDB lab file")
	}
	s := &Store{}
	offset := int64(8)
	for {
		h := make([]byte, 16)
		n, e := io.ReadFull(f, h)
		if e == io.EOF && n == 0 {
			break
		}
		if e != nil {
			if recoverTail {
				if e = f.Truncate(offset); e != nil {
					return nil, e
				}
				if e = f.Sync(); e != nil {
					return nil, e
				}
				break
			}
			return nil, ErrTornTail
		}
		count := int(binary.LittleEndian.Uint32(h))
		size := int(binary.LittleEndian.Uint32(h[4:]))
		crc := binary.LittleEndian.Uint32(h[8:])
		if count < 1 || count > MaxBatch || size != count*rowBytes || binary.LittleEndian.Uint32(h[12:]) != 0 {
			return nil, errors.New("invalid frame header")
		}
		data := make([]byte, size)
		if _, e = io.ReadFull(f, data); e != nil {
			if recoverTail {
				if e = f.Truncate(offset); e != nil {
					return nil, e
				}
				if e = f.Sync(); e != nil {
					return nil, e
				}
				break
			}
			return nil, ErrTornTail
		}
		if crc32.Checksum(data, checksum) != crc {
			return nil, errors.New("frame checksum mismatch")
		}
		b := makeBlock(data, count)
		for i := 0; i < count; i++ {
			id := binary.LittleEndian.Uint64(data[i*8:])
			if id <= s.lastID {
				return nil, errors.New("nonmonotonic event ID")
			}
			s.lastID = id
		}
		s.blocks = append(s.blocks, b)
		offset += 16 + int64(size)
	}
	return s, nil
}

func makeBlock(data []byte, n int) block {
	b := block{data: data, n: n}
	for i := 0; i < n; i++ {
		at := int64(binary.LittleEndian.Uint64(data[n*12+i*8:]))
		if i == 0 || at < b.min {
			b.min = at
		}
		if i == 0 || at > b.max {
			b.max = at
		}
	}
	return b
}
func (s *Store) Append(events []Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.poisoned || s.file == nil {
		return errors.New("store is closed, read-only or failed")
	}
	if len(events) == 0 {
		return nil
	}
	if len(events) > MaxBatch {
		return errors.New("batch too large")
	}
	last := s.lastID
	for _, e := range events {
		if e.ID <= last {
			return errors.New("event IDs must strictly increase")
		}
		last = e.ID
	}
	n := len(events)
	data := make([]byte, n*rowBytes)
	for i, e := range events {
		binary.LittleEndian.PutUint64(data[i*8:], e.ID)
		binary.LittleEndian.PutUint32(data[n*8+i*4:], e.Site)
		binary.LittleEndian.PutUint64(data[n*12+i*8:], uint64(e.At))
		binary.LittleEndian.PutUint64(data[n*20+i*8:], e.Visitor)
		binary.LittleEndian.PutUint64(data[n*28+i*8:], e.Session)
		binary.LittleEndian.PutUint16(data[n*36+i*2:], e.Country)
		binary.LittleEndian.PutUint32(data[n*38+i*4:], e.Page)
	}
	h := make([]byte, 16)
	binary.LittleEndian.PutUint32(h, uint32(n))
	binary.LittleEndian.PutUint32(h[4:], uint32(len(data)))
	binary.LittleEndian.PutUint32(h[8:], crc32.Checksum(data, checksum))
	// A failed write poisons the handle; explicit recovery is required. Successful
	// Append returns only after Sync. The prototype does not acknowledge a queue.
	frame := append(h, data...)
	written, e := s.file.Write(frame)
	if e == nil && written != len(frame) {
		e = io.ErrShortWrite
	}
	if e == nil {
		e = s.file.Sync()
	}
	if e != nil {
		s.poisoned = true
		return e
	}
	s.blocks = append(s.blocks, makeBlock(data, n))
	s.lastID = last
	return nil
}
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	s.blocks = nil
	if s.file != nil {
		return s.file.Close()
	}
	return nil
}
func (s *Store) Rows() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, b := range s.blocks {
		n += b.n
	}
	return n
}
func (s *Store) InputHash() (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	h := sha256.New()
	var buf [rowBytes]byte
	for _, b := range s.blocks {
		for i := 0; i < b.n; i++ {
			e := b.event(i)
			EncodeRow(buf[:], e)
			h.Write(buf[:])
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
func EncodeRow(buf []byte, e Event) {
	binary.LittleEndian.PutUint64(buf, e.ID)
	binary.LittleEndian.PutUint32(buf[8:], e.Site)
	binary.LittleEndian.PutUint64(buf[12:], uint64(e.At))
	binary.LittleEndian.PutUint64(buf[20:], e.Visitor)
	binary.LittleEndian.PutUint64(buf[28:], e.Session)
	binary.LittleEndian.PutUint16(buf[36:], e.Country)
	binary.LittleEndian.PutUint32(buf[38:], e.Page)
}
func (b block) event(i int) Event {
	d := b.data
	n := b.n
	return Event{binary.LittleEndian.Uint64(d[i*8:]), binary.LittleEndian.Uint32(d[n*8+i*4:]), int64(binary.LittleEndian.Uint64(d[n*12+i*8:])), binary.LittleEndian.Uint64(d[n*20+i*8:]), binary.LittleEndian.Uint64(d[n*28+i*8:]), binary.LittleEndian.Uint16(d[n*36+i*2:]), binary.LittleEndian.Uint32(d[n*38+i*4:])}
}
