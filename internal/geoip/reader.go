package geoip

import (
	"errors"
	"log"
	"math"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
	"github.com/plost-dev/plost/internal/ingest"
)

// CheckEvery controls how often Reader checks the MaxMind file signature on disk for replacement.
const CheckEvery = time.Minute

// CountryCodePattern matches two-letter uppercase ISO 3166-1 alpha-2 country codes.
var CountryCodePattern = regexp.MustCompile(`^[A-Z]{2}$`)

var regionCodePattern = regexp.MustCompile(`^[A-Z0-9]{1,3}$`)
var secondLevelMaps = map[string]bool{"FR": true, "GB": true, "IT": true, "ES": true, "BE": true, "IE": true, "PH": true}

// GeoPlace names an IP address's province/state and city below its country.
type GeoPlace struct {
	Region string
	City   string
	CityZh string
}

type geoDB struct {
	reader *maxminddb.Reader
	sig    FileSig
}

// FileSig captures a backing MMDB file's size and modification timestamp for reload comparison.
type FileSig struct {
	Size int64
	Mod  time.Time
}

func sigOf(info os.FileInfo) FileSig { return FileSig{Size: info.Size(), Mod: info.ModTime()} }

// Reader memory-maps a MaxMind DB file and reloads asynchronously when replaced via atomic rename.
type Reader struct {
	path      string
	mu        sync.Mutex
	revision  uint64
	db        atomic.Pointer[geoDB]
	failed    atomic.Pointer[FileSig]
	checked   atomic.Int64
	reloading atomic.Bool
}

// OpenReader opens and validates a required external MaxMind DB file.
func OpenReader(path string) (*Reader, error) {
	g := &Reader{path: path}
	db, err := g.read()
	if err != nil {
		return nil, err
	}
	g.db.Store(db)
	g.checked.Store(time.Now().Unix())
	return g, nil
}

// NewManagedReader initializes a Reader whose managed MMDB file may arrive or update later.
func NewManagedReader(path string) *Reader {
	g := &Reader{path: path}
	if db, err := g.read(); err == nil {
		g.db.Store(db)
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Printf("GeoIP database not loaded: %v", err)
	}
	g.checked.Store(time.Now().Unix())
	return g
}

// Ready reports whether an MMDB database is currently mapped.
func (g *Reader) Ready() bool { return g != nil && g.db.Load() != nil }

// FileMetadata returns the mapped database's build epoch and file mtime unix seconds.
func (g *Reader) FileMetadata() (builtAt, changedAt int64, ok bool) {
	if g == nil {
		return 0, 0, false
	}
	db := g.db.Load()
	if db == nil {
		return 0, 0, false
	}
	return int64(db.reader.Metadata.BuildEpoch), db.sig.Mod.Unix(), true
}

// Load immediately opens or reloads the MMDB file on disk.
func (g *Reader) Load() error {
	db, err := g.read()
	if err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.revision++
	g.failed.Store(nil)
	g.db.Store(db)
	return nil
}

// Unload drops the current MMDB mapping so memory can be reclaimed once lookups finish.
func (g *Reader) Unload() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.revision++
	g.failed.Store(nil)
	g.db.Store(nil)
}

// Reloading reports whether an asynchronous file reload goroutine is currently running.
func (g *Reader) Reloading() bool { return g.reloading.Load() }

// ResetCheck clears the check cooldown timestamp so the next lookup or Refresh stats disk immediately.
func (g *Reader) ResetCheck() { g.checked.Store(0) }

// Refresh stats the backing MMDB file when the cooldown expires and reloads asynchronously if changed.
func (g *Reader) Refresh(now time.Time) { g.refresh(now) }

// FailedSig returns the file signature of the most recent failed reload attempt, if any.
func (g *Reader) FailedSig() *FileSig { return g.failed.Load() }

// ActiveDB returns the underlying currently loaded database pointer (for identity checks in tests).
func (g *Reader) ActiveDB() any { return g.db.Load() }

func (g *Reader) read() (*geoDB, error) {
	info, err := os.Stat(g.path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	reader, err := maxminddb.Open(g.path)
	if err != nil {
		return nil, err
	}
	return &geoDB{reader: reader, sig: sigOf(info)}, nil
}

func (g *Reader) refresh(now time.Time) {
	last := g.checked.Load()
	if now.Unix()-last < int64(CheckEvery/time.Second) || !g.checked.CompareAndSwap(last, now.Unix()) {
		return
	}
	g.mu.Lock()
	revision := g.revision
	info, err := os.Stat(g.path)
	if err != nil {
		g.mu.Unlock()
		return
	}
	sig := sigOf(info)
	if cur, failed := g.db.Load(), g.failed.Load(); (cur != nil && sig == cur.sig) || (failed != nil && sig == *failed) || !g.reloading.CompareAndSwap(false, true) {
		g.mu.Unlock()
		return
	}
	g.mu.Unlock()
	go func() {
		defer g.reloading.Store(false)
		db, err := g.read()
		g.mu.Lock()
		defer g.mu.Unlock()
		if revision != g.revision {
			return
		}
		if err != nil {
			log.Printf("GeoIP database not reloaded: %v", err)
			g.failed.Store(&sig)
			return
		}
		g.failed.Store(nil)
		g.db.Store(db)
	}()
}

type geoRecord struct {
	Country struct {
		ISOCode string `maxminddb:"iso_code"`
	} `maxminddb:"country"`
	Subdivisions []struct {
		ISOCode string `maxminddb:"iso_code"`
	} `maxminddb:"subdivisions"`
	City struct {
		Names map[string]string `maxminddb:"names"`
	} `maxminddb:"city"`
	Location struct {
		Latitude  *float64 `maxminddb:"latitude"`
		Longitude *float64 `maxminddb:"longitude"`
	} `maxminddb:"location"`
}

// Location returns rounded latitude/longitude coordinates for a public address when available.
func (g *Reader) Location(ip netip.Addr, now time.Time) (lat, lon float64, ok bool) {
	g.refresh(now)
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return 0, 0, false
	}
	db := g.db.Load()
	if db == nil {
		return 0, 0, false
	}
	var rec geoRecord
	if err := db.reader.Lookup(ip).Decode(&rec); err != nil || rec.Location.Latitude == nil || rec.Location.Longitude == nil {
		return 0, 0, false
	}
	round := func(v float64) float64 { return math.Round(v*100) / 100 }
	return round(*rec.Location.Latitude), round(*rec.Location.Longitude), true
}

// Country returns the two-letter ISO country code for a public IP address, or "".
func (g *Reader) Country(ip netip.Addr, now time.Time) string {
	g.refresh(now)
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return ""
	}
	db := g.db.Load()
	if db == nil {
		return ""
	}
	var rec geoRecord
	if err := db.reader.Lookup(ip).Decode(&rec); err != nil {
		return ""
	}
	code := strings.ToUpper(rec.Country.ISOCode)
	if !CountryCodePattern.MatchString(code) {
		return ""
	}
	return code
}

// Region resolves the country code, ISO 3166-2 subdivision code, and city labels for a public IP.
func (g *Reader) Region(ip netip.Addr, now time.Time) (country string, place GeoPlace) {
	g.refresh(now)
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return "", GeoPlace{}
	}
	db := g.db.Load()
	if db == nil {
		return "", GeoPlace{}
	}
	var rec geoRecord
	if err := db.reader.Lookup(ip).Decode(&rec); err != nil {
		return "", GeoPlace{}
	}
	country = strings.ToUpper(rec.Country.ISOCode)
	if !CountryCodePattern.MatchString(country) {
		return "", GeoPlace{}
	}
	if n := len(rec.Subdivisions); n > 0 {
		level := rec.Subdivisions[0]
		if secondLevelMaps[country] {
			level = rec.Subdivisions[n-1]
		}
		if code := strings.ToUpper(level.ISOCode); regionCodePattern.MatchString(code) {
			place.Region = country + "-" + code
		}
	}
	place.City = ingest.Short(strings.TrimSpace(rec.City.Names["en"]), 100)
	place.CityZh = ingest.Short(strings.TrimSpace(rec.City.Names["zh-CN"]), 100)
	if place.City == "" {
		place.City = place.CityZh
	}
	return country, place
}

var chinaProvinces = map[string]string{
	"北京": "BJ", "天津": "TJ", "河北": "HE", "山西": "SX", "内蒙古": "NM", "辽宁": "LN", "吉林": "JL", "黑龙江": "HL",
	"上海": "SH", "江苏": "JS", "浙江": "ZJ", "安徽": "AH", "福建": "FJ", "江西": "JX", "山东": "SD", "河南": "HA",
	"湖北": "HB", "湖南": "HN", "广东": "GD", "广西": "GX", "海南": "HI", "重庆": "CQ", "四川": "SC", "贵州": "GZ",
	"云南": "YN", "西藏": "XZ", "陕西": "SN", "甘肃": "GS", "青海": "QH", "宁夏": "NX", "新疆": "XJ",
}

// ChinaRegionCode converts a Chinese province name into its ISO 3166-2 CN-* code when known.
func ChinaRegionCode(name string) string {
	name = strings.TrimSpace(name)
	for _, suffix := range []string{"维吾尔自治区", "壮族自治区", "回族自治区", "自治区", "特别行政区", "省", "市"} {
		name = strings.TrimSuffix(name, suffix)
	}
	if code, ok := chinaProvinces[name]; ok {
		return "CN-" + code
	}
	return ingest.Short(name, 100)
}
