package plost

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/fxamacker/cbor/v2"
)

// A disposable, one-use checkpoint. Change the format tag whenever the
// aggregation rules or schema change. No writes on the reporting path.
const historyImageName = ".plost-history-v1"
const historyImageLimit = 16 << 20

type historyImage struct {
	Site                    int64
	Zone, Interval          string
	From, To, Cutoff, MaxID int64
	Totals                  Overview
	Points                  []Point
	Panels                  Report
	Details                 map[string][]Row
	Ends                    []byte
	EndMax                  int64
	Paths                   map[string][4]int64
	PathTail                int64
	PathLeft                int
	Properties              map[string]int64
	PropertyTail            int64
	PropertyLeft            int
}

func snapshotHistory(c *historyCheckpoint) *historyImage {
	if c == nil {
		return nil
	}
	r := c.rng
	img := &historyImage{
		Site: c.site, Zone: c.zone, Interval: c.interval, From: r.From.Unix(), To: r.To.Unix(),
		Cutoff: r.eventCutoff, MaxID: *r.maxEventID, Totals: c.totals, Points: c.points,
		Panels: c.panels, Details: map[string][]Row{},
	}
	img.Panels.Details = nil
	for key, value := range c.panels.Details {
		if rows, ok := value.([]Row); ok {
			img.Details[key] = rows
		}
	}
	if c.ends != nil {
		if len(c.ends.bits) > 8<<20 {
			return nil
		}
		img.Ends = c.ends.bits
		img.EndMax = c.ends.maxID
	}
	if c.paths != nil {
		img.Paths, img.PathTail, img.PathLeft = c.paths.labels, c.paths.tail, c.paths.left
	}
	if c.properties != nil {
		img.Properties, img.PropertyTail, img.PropertyLeft = c.properties.counts, c.properties.tail, c.properties.left
	}
	return img
}

func (img *historyImage) checkpoint() *historyCheckpoint {
	if img == nil || img.MaxID < 0 {
		return nil
	}
	zone, err := time.LoadLocation(img.Zone)
	if err != nil {
		return nil
	}
	c := &historyCheckpoint{site: img.Site, zone: img.Zone, interval: img.Interval,
		rng:    Range{Period: "all", From: time.Unix(img.From, 0).In(zone), To: time.Unix(img.To, 0).In(zone), eventCutoff: img.Cutoff, maxEventID: &img.MaxID},
		totals: img.Totals, points: img.Points, panels: img.Panels}
	c.panels.Details = map[string]any{}
	for key, rows := range img.Details {
		c.panels.Details[key] = rows
	}
	if len(img.Ends) > 0 {
		if img.EndMax < 0 || img.EndMax > img.MaxID || int64(len(img.Ends)) != img.EndMax/4+1 {
			return nil
		}
		c.ends = &nativeEndpoints{bits: img.Ends, maxID: img.EndMax}
	}
	if img.Paths != nil && c.ends != nil {
		c.paths = &pathCounts{img.Paths, img.PathTail, img.PathLeft}
	}
	if img.Properties != nil {
		c.properties = &propertyCounts{img.Properties, img.PropertyTail, img.PropertyLeft}
	}
	return c
}

// The encrypted payload format is unchanged. This prefix selects the new
// authenticated digest. Old checkpoints still require the original whole-file SHA.
const historyBlockTag = "plost-sha256-1M-v1\x00"
const historyBlockSize = 1 << 20

func historyDigest(dir string) []byte { return checkedHistoryDigest(dir, true) }

// Under the directory lock, require a stable closed database and no WAL.
// Allow one second per 64 MiB, bounded to leave time for shutdown.
func checkedHistoryDigest(dir string, blocks bool) []byte {
	path := filepath.Join(dir, "plost.odb")
	noWAL := func() bool { _, err := os.Lstat(path + "-wal"); return os.IsNotExist(err) }
	if !noWAL() {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() == 0 {
		return nil
	}
	size := before.Size()
	deadline := time.Now().Add(time.Duration(min(12, max(5, 1+(size-1)/(64<<20)))) * time.Second)
	h := sha256.New()
	if blocks {
		h.Write([]byte(historyBlockTag))
		h.Write(binary.LittleEndian.AppendUint64(nil, uint64(size)))
	}
	// Hash independent blocks concurrently, then commit their digests in
	// file order. No sampled pages, no dependence on worker count.
	workers := int(min(int64(runtime.GOMAXPROCS(0)), 4, 1+(size-1)/historyBlockSize))
	if !blocks {
		workers = 1
	}
	buf := make([]byte, min(size, int64(workers*historyBlockSize)))
	var sums [4][sha256.Size]byte
	for offset := int64(0); offset < size; {
		if time.Now().After(deadline) {
			return nil
		}
		b := buf[:min(int64(len(buf)), size-offset)]
		if _, err = io.ReadFull(f, b); err != nil {
			return nil
		}
		offset += int64(len(b))
		if !blocks {
			h.Write(b)
			continue
		}
		var wg sync.WaitGroup
		count := 0
		for i := 0; i < len(b); i += historyBlockSize {
			j := count
			count++
			block := b[i:min(i+historyBlockSize, len(b))]
			wg.Go(func() { sums[j] = sha256.Sum256(block) })
		}
		wg.Wait()
		for _, sum := range sums[:count] {
			h.Write(sum[:])
		}
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || after.Size() != size || !before.ModTime().Equal(after.ModTime()) || !noWAL() || time.Now().After(deadline) {
		return nil
	}
	return h.Sum(nil)
}

func (a *App) historyCipher() cipher.AEAD {
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(historyImageName))
	block, _ := aes.NewCipher(mac.Sum(nil))
	gcm, _ := cipher.NewGCMWithRandomNonce(block)
	return gcm
}

func (a *App) saveHistory() {
	if !a.isOpenDB() || len(a.secret) != 32 {
		return
	}
	s := &a.history
	s.mu.Lock()
	images := [3]*historyImage{snapshotHistory(s.summary), snapshotHistory(s.full), snapshotHistory(s.parts)}
	s.mu.Unlock()
	if images == [3]*historyImage{} {
		return
	}
	data, err := cbor.Marshal(images)
	if err != nil || len(data)+32+len(historyBlockTag) > historyImageLimit {
		return
	}
	dir := a.cfg.DataDir
	digest := historyDigest(dir)
	if digest == nil {
		return
	}
	sealed := a.historyCipher().Seal([]byte(historyBlockTag), nil, data, digest)
	// An interrupted write fails authentication and is discarded on open.
	f, err := os.OpenFile(filepath.Join(dir, historyImageName), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	_, err = f.Write(sealed)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		_ = os.Remove(f.Name())
	}
}

type sealedHistory struct{ data, digest []byte }

func readHistoryImage(cfg Config) sealedHistory {
	if cfg.DatabaseEngine != "opendb" {
		return sealedHistory{}
	}
	path := filepath.Join(cfg.DataDir, historyImageName)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return sealedHistory{}
	}
	defer os.Remove(path)
	if info.Size() > historyImageLimit || info.Size() < 28 {
		return sealedHistory{}
	}
	f, err := os.Open(path)
	if err != nil {
		return sealedHistory{}
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, historyImageLimit+1))
	if err != nil || int64(len(data)) != info.Size() {
		return sealedHistory{}
	}
	blocks := bytes.HasPrefix(data, []byte(historyBlockTag))
	if blocks {
		data = data[len(historyBlockTag):]
	}
	if len(data) < 28 {
		return sealedHistory{}
	}
	return sealedHistory{data, checkedHistoryDigest(cfg.DataDir, blocks)}
}
func (a *App) restoreHistory(saved sealedHistory) {
	if saved.digest == nil || len(a.secret) != 32 {
		return
	}
	data, err := a.historyCipher().Open(saved.data[:0], nil, saved.data, saved.digest)
	if err != nil {
		return
	}
	var images [3]*historyImage
	if cbor.Unmarshal(data, &images) != nil {
		return
	}
	a.history.summary = images[0].checkpoint()
	a.history.full = images[1].checkpoint()
	a.history.parts = images[2].checkpoint()
}
