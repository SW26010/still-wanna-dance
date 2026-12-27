package cacheproxy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"time"

	"still-wanna-dance/internal/catalogmeta"
)

var ErrInvalidCatalogMapping = catalogmeta.ErrInvalidMapping

// CatalogSong is the fixed upstream song schema. Pointers preserve unknown
// values independently from zero, false, and the empty string.
type CatalogSong struct {
	ID            int64           `json:"id"`
	MD5           string          `json:"-"`
	Name          *string         `json:"name"`
	Artist        *string         `json:"artist"`
	Dancer        *string         `json:"dancer"`
	PlayerCount   *int64          `json:"playerCount"`
	Volume        *float64        `json:"volume"`
	Start         *float64        `json:"start"`
	End           *float64        `json:"end"`
	Flip          *bool           `json:"flip"`
	DoubleWidth   *bool           `json:"double_width"`
	SkipRandom    *bool           `json:"skip_random"`
	DisablePublic *bool           `json:"disable_public"`
	RPE           *int64          `json:"rpe"`
	Major         *string         `json:"major"`
	GroupName     *string         `json:"groupName"`
	Tags          json.RawMessage `json:"tag"`
	ShaderMotion  json.RawMessage `json:"shader_motion"`
}

type Catalog struct {
	Revision string
	Songs    []CatalogSong
}

func ParseCatalogTime(value string) (time.Time, error) {
	return catalogmeta.ParseTime(value)
}

// ParseCatalog validates the complete Udon response before publication.
func ParseCatalog(body []byte) (Catalog, error) {
	return ReadCatalog(bytes.NewReader(body))
}

// ReadCatalog validates a complete response without buffering the entire body.
func ReadCatalog(r io.Reader) (Catalog, error) {
	base, err := catalogmeta.Read(r)
	c := Catalog{Revision: base.Revision}
	if err != nil {
		return c, err
	}
	c.Songs = make([]CatalogSong, 0, len(base.Entries))
	for i, entry := range base.Entries {
		var fields struct {
			CatalogSong
			SkipRandom    *catalogFlag `json:"skip_random"`
			DisablePublic *catalogFlag `json:"disable_public"`
		}
		if err := json.Unmarshal(entry.Raw, &fields); err != nil {
			return c, fmt.Errorf("清单资料格式无效: %w", err)
		}
		// The fields own their data. Let GC reclaim each raw song as we go.
		base.Entries[i].Raw = nil
		song := fields.CatalogSong
		song.SkipRandom, song.DisablePublic = (*bool)(fields.SkipRandom), (*bool)(fields.DisablePublic)
		song.GroupName, song.Major = entry.GroupName, entry.Major
		if string(song.ShaderMotion) == `""` {
			song.ShaderMotion = json.RawMessage("[]")
		}
		if string(song.Tags) == "null" {
			song.Tags = json.RawMessage("[]")
		}
		c.Songs = append(c.Songs, song)
	}
	return normalizeOwnedCatalog(c)
}

// Udon also encodes skip_random and disable_public as zero or one.
type catalogFlag bool

func (f *catalogFlag) UnmarshalJSON(raw []byte) error {
	switch string(raw) {
	case "0", "1":
		*f = raw[0] == '1'
		return nil
	default:
		return json.Unmarshal(raw, (*bool)(f))
	}
}

func normalizeCatalog(c Catalog) (Catalog, error) {
	// Store callers retain their input. The parser already owns its song slice.
	c.Songs = append([]CatalogSong(nil), c.Songs...)
	return normalizeOwnedCatalog(c)
}

func normalizeOwnedCatalog(c Catalog) (Catalog, error) {
	if len(c.Songs) == 0 {
		return c, fmt.Errorf("清单为空")
	}
	if _, err := ParseCatalogTime(c.Revision); err != nil {
		return c, err
	}
	sort.Slice(c.Songs, func(i, j int) bool { return c.Songs[i].ID < c.Songs[j].ID })
	// Tags and shader motions often repeat. Bound reuse to a few short arrays
	// in this catalog and give each field its own writable bytes.
	const maxArrays, maxArrayBytes = 128, 512
	arrays := make(map[string]json.RawMessage)
	for i := range c.Songs {
		s := &c.Songs[i]
		if s.ID <= 0 || (i > 0 && c.Songs[i-1].ID == s.ID) {
			return c, fmt.Errorf("%w: %d", ErrInvalidCatalogMapping, s.ID)
		}
		// Preserve Unity single-precision volume.
		if s.Volume != nil {
			v := float64(float32(*s.Volume))
			if math.IsInf(v, 0) || math.IsNaN(v) {
				return c, fmt.Errorf("清单音量无效: %d", s.ID)
			}
			s.Volume = &v
		}
		for _, raw := range []*json.RawMessage{&s.Tags, &s.ShaderMotion} {
			if bytes.Equal(*raw, []byte("[]")) {
				continue
			}
			if len(*raw) == 0 || string(bytes.TrimSpace(*raw)) == "null" {
				*raw = nil
				continue
			}
			if cached, ok := arrays[string(*raw)]; ok {
				*raw = bytes.Clone(cached)
				continue
			}
			var value []any
			decoder := json.NewDecoder(bytes.NewReader(*raw))
			decoder.UseNumber()
			if err := decoder.Decode(&value); err != nil {
				return c, fmt.Errorf("清单数组格式无效: %w", err)
			}
			normalized, err := json.Marshal(value)
			if err != nil {
				return c, err
			}
			if len(*raw) <= maxArrayBytes && len(arrays) < maxArrays {
				arrays[string(*raw)] = normalized
			}
			*raw = normalized
		}
	}
	return c, nil
}
