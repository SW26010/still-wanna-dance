// Package measure writes aggregate-only, paired experiment observations.
// It is test support, never part of a product binary.
package measure

import (
	"encoding/json"
	"testing"
)

type Sample map[string]float64

func Log(t *testing.T, scene, arm string, seed int, metrics Sample, delivered ...float64) {
	t.Helper()
	row, err := json.Marshal(struct {
		Scene, Arm string
		Seed       int
		Metrics    Sample
		Delivered  []float64
	}{scene, arm, seed, metrics, delivered})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("PAIR %s", row)
}
