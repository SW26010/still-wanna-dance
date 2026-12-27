// Package catalogmeta validates the Udon catalog.
// Consumers may sample identities or parse full song metadata independently.
package catalogmeta

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

var ErrInvalidMapping = errors.New("清单歌曲 ID 无效或重复")

type Entry struct {
	ID        int64           `json:"id"`
	Raw       json.RawMessage `json:"-"`
	GroupName *string         `json:"-"`
	Major     *string         `json:"-"`
}

type Catalog struct {
	Revision string
	Entries  []Entry
}

// ParseTime treats the upstream civil timestamp as a common comparison axis;
// UTC is not a claim about the publisher's time zone.
func ParseTime(value string) (time.Time, error) {
	if len(value) != 14 {
		return time.Time{}, fmt.Errorf("清单时间必须为 YYYYMMDDhhmmss")
	}
	t, err := time.Parse("20060102150405", value)
	if err != nil {
		return time.Time{}, fmt.Errorf("清单时间无效: %w", err)
	}
	return t, nil
}

// ReadRevision consumes one complete catalog without retaining song data.
// The result is suitable for route checks and version comparisons only.
func ReadRevision(r io.Reader) (string, error) {
	var envelope struct {
		Time   string `json:"time"`
		Groups struct {
			Contents []struct {
				SongInfos []struct{} `json:"songInfos"`
			} `json:"contents"`
		} `json:"groups"`
	}
	// Match Read's field and duplicate-key rules, but skip the legacy
	// error-reporting pre-pass that buffers the entire value.
	err := jsonv2.UnmarshalRead(r, &envelope, json.DefaultOptionsV1(), json.ReportErrorsWithLegacySemantics(false))
	revision := envelope.Time
	_, timeErr := ParseTime(revision)
	if timeErr != nil {
		revision = ""
	}
	if err != nil {
		return revision, fmt.Errorf("清单格式无效: %w", err)
	}
	count := 0
	for _, group := range envelope.Groups.Contents {
		if group.SongInfos == nil {
			return revision, errors.New("清单缺少歌曲数组")
		}
		count += len(group.SongInfos)
	}
	if count == 0 {
		return revision, errors.New("清单为空")
	}
	return revision, timeErr
}

func Parse(body []byte) (Catalog, error) {
	return Read(bytes.NewReader(body))
}

// Read validates identities and keeps the raw songs for metadata validation.
func Read(r io.Reader) (Catalog, error) {
	var envelope struct {
		Time   string `json:"time"`
		Groups struct {
			Contents []struct {
				GroupName *string           `json:"groupName"`
				Major     *string           `json:"major"`
				SongInfos []json.RawMessage `json:"songInfos"`
			} `json:"contents"`
		} `json:"groups"`
	}
	dec := jsontext.NewDecoder(r, json.DefaultOptionsV1(), json.ReportErrorsWithLegacySemantics(false))
	err := jsonv2.UnmarshalDecode(dec, &envelope)
	revision, err := finishCatalog(dec, envelope.Time, err)
	c := Catalog{Revision: revision}
	if err != nil {
		return c, fmt.Errorf("清单格式无效: %w", err)
	}
	count := 0
	for _, group := range envelope.Groups.Contents {
		count += len(group.SongInfos)
	}
	c.Entries = make([]Entry, 0, count)
	seen := make(map[int64]bool, count)
	for _, group := range envelope.Groups.Contents {
		if group.SongInfos == nil {
			return c, fmt.Errorf("清单缺少歌曲数组")
		}
		for _, raw := range group.SongInfos {
			var entry Entry
			if err := json.Unmarshal(raw, &entry); err != nil {
				return c, fmt.Errorf("%w: %v", ErrInvalidMapping, err)
			}
			if entry.ID <= 0 || seen[entry.ID] {
				return c, fmt.Errorf("%w: %d", ErrInvalidMapping, entry.ID)
			}
			seen[entry.ID] = true
			entry.Raw = raw
			entry.GroupName, entry.Major = group.GroupName, group.Major
			c.Entries = append(c.Entries, entry)
		}
	}
	if len(c.Entries) == 0 {
		return c, fmt.Errorf("清单为空")
	}
	if _, err := ParseTime(c.Revision); err != nil {
		return c, err
	}
	return c, nil
}

// A field type error can precede the diagnostic time. Finish that object
// without materializing more songs. Broken or trailing JSON has no time.
func finishCatalog(dec *jsontext.Decoder, revision string, decodeErr error) (string, error) {
	if decodeErr != nil {
		if _, ok := errors.AsType[*jsonv2.SemanticError](decodeErr); !ok {
			return "", decodeErr
		}
	}
	for dec.StackDepth() > 0 {
		token, err := dec.ReadToken()
		if err != nil {
			return "", err
		}
		if dec.StackDepth() != 1 || token.Kind() != jsontext.KindString {
			continue
		}
		// Object names and values both count, so even positions are values.
		kind, n := dec.StackIndex(1)
		if kind == jsontext.KindBeginObject && n%2 == 0 && strings.EqualFold(string(dec.StackPointer()), "/time") {
			revision = token.String()
		}
	}
	if _, err := dec.ReadToken(); err != io.EOF {
		if err == nil {
			err = errors.New("清单包含多个 JSON 值")
		}
		return "", err
	}
	return revision, decodeErr
}
