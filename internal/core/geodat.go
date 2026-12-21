package core

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Category is one list inside geoip.dat / geosite.dat with its entry count.
type Category struct {
	Code  string `json:"code"`
	Count int    `json:"count"`
}

// GeoDetail describes a local geodata file.
type GeoDetail struct {
	Name       string     `json:"name"`
	Size       int64      `json:"size"`
	Modified   string     `json:"modified,omitempty"`
	Missing    bool       `json:"missing,omitempty"`
	SHA256     string     `json:"sha256,omitempty"`
	Version    string     `json:"version,omitempty"` // release tag when installed by StarGate
	Source     string     `json:"source,omitempty"`
	Categories int        `json:"categories"`
	Key        []Category `json:"key"` // well-known lists StarGate relies on
	Err        string     `json:"error,omitempty"`
}

// KeyCategories are the lists StarGate's routing uses, shown with their counts.
var KeyCategories = map[string][]string{
	"geoip.dat":   {"cn", "private", "telegram", "google", "netflix"},
	"geosite.dat": {"cn", "gfw", "greatfire", "geolocation-!cn", "category-ads-all", "private", "google", "apple-cn"},
}

// RequiredCategories must be present for StarGate's built-in modes to work.
var RequiredCategories = map[string][]string{
	"geoip.dat":   {"cn", "private"},
	"geosite.dat": {"cn", "gfw", "private"},
}

// ParseGeo returns the categories (lower-case code -> entry count) of a
// geoip.dat/geosite.dat file. Both are protobuf lists of
// {1: country_code string, 2: repeated entry}.
func ParseGeo(b []byte) (map[string]int, error) {
	out := map[string]int{}
	err := walk(b, func(field int, val []byte) error {
		if field != 1 {
			return nil
		}
		var code string
		count := 0
		if err := walk(val, func(f int, v []byte) error {
			switch f {
			case 1:
				code = strings.ToLower(string(v))
			case 2:
				count++
			}
			return nil
		}); err != nil {
			return err
		}
		if code == "" {
			return errors.New("条目缺少名称")
		}
		out[code] += count
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("文件中没有任何分类")
	}
	return out, nil
}

var errCorrupt = errors.New("文件格式损坏")

// walk iterates the length-delimited fields of a protobuf message (other
// wire types are skipped).
func walk(b []byte, fn func(field int, val []byte) error) error {
	for i := 0; i < len(b); {
		key, n := uvarint(b[i:])
		if n <= 0 {
			return errCorrupt
		}
		i += n
		field, wt := int(key>>3), key&7
		switch wt {
		case 0:
			_, n := uvarint(b[i:])
			if n <= 0 {
				return errCorrupt
			}
			i += n
		case 1:
			i += 8
		case 5:
			i += 4
		case 2:
			l, n := uvarint(b[i:])
			if n <= 0 || uint64(len(b)-i-n) < l {
				return errCorrupt
			}
			i += n
			if err := fn(field, b[i:i+int(l)]); err != nil {
				return err
			}
			i += int(l)
		default:
			return errCorrupt
		}
		if i > len(b) {
			return errCorrupt
		}
	}
	return nil
}

func uvarint(b []byte) (uint64, int) {
	var x uint64
	var s uint
	for i, c := range b {
		if i == 10 {
			return 0, -1
		}
		if c < 0x80 {
			return x | uint64(c)<<s, i + 1
		}
		x |= uint64(c&0x7f) << s
		s += 7
	}
	return 0, 0
}

// checkGeo parses data and verifies the required categories exist.
func checkGeo(name string, data []byte) (map[string]int, error) {
	cats, err := ParseGeo(data)
	if err != nil {
		return nil, err
	}
	var miss []string
	for _, c := range RequiredCategories[name] {
		if cats[c] == 0 {
			miss = append(miss, c)
		}
	}
	if len(miss) > 0 {
		return cats, errors.New("缺少必需的分类: " + strings.Join(miss, ", "))
	}
	return cats, nil
}

type geoCacheEntry struct {
	size  int64
	mod   time.Time
	value GeoDetail
}

var (
	geoCacheMu sync.Mutex
	geoCache   = map[string]geoCacheEntry{}
)

// Geo inspects a local geodata file (parsed results are cached by size/mtime).
func Geo(assetDir, name string) GeoDetail {
	path := assetDir + "/" + name
	fi, err := os.Stat(path)
	if err != nil {
		return GeoDetail{Name: name, Missing: true, Key: []Category{}}
	}
	geoCacheMu.Lock()
	c, ok := geoCache[path]
	geoCacheMu.Unlock()
	meta := readMeta(assetDir)[name]
	if ok && c.size == fi.Size() && c.mod.Equal(fi.ModTime()) {
		v := c.value
		v.Version, v.Source = meta.Version, meta.Source
		return v
	}
	d := GeoDetail{Name: name, Size: fi.Size(), Modified: fi.ModTime().Format(time.RFC3339), Key: []Category{}}
	data, err := os.ReadFile(path)
	if err != nil {
		d.Err = err.Error()
		return d
	}
	h := sha256.Sum256(data)
	d.SHA256 = hex.EncodeToString(h[:])
	cats, err := checkGeo(name, data)
	if cats != nil {
		d.Categories = len(cats)
		for _, k := range KeyCategories[name] {
			if n, ok := cats[k]; ok {
				d.Key = append(d.Key, Category{k, n})
			}
		}
	}
	if err != nil {
		d.Err = err.Error()
	}
	geoCacheMu.Lock()
	geoCache[path] = geoCacheEntry{fi.Size(), fi.ModTime(), d}
	geoCacheMu.Unlock()
	d.Version, d.Source = meta.Version, meta.Source
	return d
}

// GeoCategories returns all category codes of a local file, sorted.
func GeoCategories(assetDir, name string) ([]Category, error) {
	data, err := os.ReadFile(assetDir + "/" + name)
	if err != nil {
		return nil, err
	}
	cats, err := ParseGeo(data)
	if err != nil {
		return nil, err
	}
	out := make([]Category, 0, len(cats))
	for k, v := range cats {
		out = append(out, Category{k, v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, nil
}
