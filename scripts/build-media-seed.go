//go:build ignore

// Build from one saved Udon response and the local media projection.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	mediaseed "still-wanna-dance/data/media-seed"
	"still-wanna-dance/internal/catalogmeta"
)

func main() {
	version := flag.String("version", "", "distribution snapshot version (YYYYMMDDhhmmss)")
	out := flag.String("out", "data/media-seed/media-seed.json", "output file")
	reference := flag.String("reference", "", "required sanitized local snapshot from export-media-seed.py")
	flag.Parse()
	if err := generate(*version, *out, *reference, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generate(version, out, reference string, inputs []string) error {
	if _, err := catalogmeta.ParseTime(version); err != nil {
		return err
	}
	if len(inputs) != 1 || reference == "" {
		return fmt.Errorf("provide one saved Udon catalog and -reference from export-media-seed.py")
	}
	udon, err := os.ReadFile(inputs[0])
	if err != nil {
		return err
	}
	catalog, err := catalogmeta.Parse(udon)
	if err != nil {
		return fmt.Errorf("%s: %w", inputs[0], err)
	}
	projection, err := os.ReadFile(reference)
	if err != nil {
		return err
	}
	// Udon has no checksums. Preserve historical mappings even when the
	// corresponding song is no longer in the current catalog.
	var seed mediaseed.Snapshot
	decoder := json.NewDecoder(bytes.NewReader(projection))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&seed); err != nil {
		return err
	}
	if _, err := catalogmeta.ParseTime(seed.Version); err != nil {
		return err
	}
	if len(seed.Media) == 0 {
		return fmt.Errorf("no MD5 resources in reference")
	}
	media := make(map[string]bool, len(seed.Media))
	for _, resource := range seed.Media {
		key := resource.MD5
		decoded, err := hex.DecodeString(key)
		if err != nil || len(decoded) != 16 || strings.ToLower(key) != key || media[key] || (resource.ByteSize != nil && *resource.ByteSize <= 0) {
			return fmt.Errorf("invalid or duplicate reference media")
		}
		media[key] = true
	}
	sort.Slice(seed.Media, func(i, j int) bool { return seed.Media[i].MD5 < seed.Media[j].MD5 })
	sort.Slice(seed.SongMedia, func(i, j int) bool { return seed.SongMedia[i].ID < seed.SongMedia[j].ID })
	for i, mapping := range seed.SongMedia {
		if !media[mapping.MD5] || mapping.ID <= 0 || (i > 0 && seed.SongMedia[i-1].ID == mapping.ID) {
			return fmt.Errorf("invalid or duplicate reference mapping")
		}
	}
	seed.Sources = []mediaseed.Source{
		{Name: "udon.json", Revision: catalog.Revision, SHA256: fmt.Sprintf("%x", sha256.Sum256(udon))},
		{Name: "local-media-projection", Revision: seed.Version, SHA256: fmt.Sprintf("%x", sha256.Sum256(projection))},
	}
	seed.Version = version
	body, err := json.MarshalIndent(seed, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, append(body, '\n'), 0600); err != nil {
		return err
	}
	fmt.Printf("seed %s: %d media, %d song mappings\n", version, len(seed.Media), len(seed.SongMedia))
	return nil
}
