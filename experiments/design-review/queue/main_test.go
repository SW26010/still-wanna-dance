package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestQueueAndRetryBoundaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.txt")
	const events = `2026.01.01 00:00:00 [VideoQueueManager] OnPreSerialization: queue info serialized: [{"songId":7},{"songId":3}]
2026.01.01 00:04:59 [VideoQueueManager] OnPreSerialization: queue info serialized: [{"songId":3}]
2026.01.01 00:05:00 [VideoQueueManager] PlayQueueVideo: index = 0, userData = {"songId":3}
2026.01.01 00:05:01 USharpVideo (WannaDance) Retrying load: https://api.udon.dance/Api/Songs/play?id=3
2026.01.01 00:05:04 USharpVideo (WannaDance) Started video: https://api.udon.dance/Api/Songs/play?id=3
2026.01.01 00:05:05 USharpVideo (WannaDance) Retrying load: https://api.udon.dance/Api/Songs/play?id=3
2026.01.01 00:05:06 [Behaviour] OnLeftRoom
2026.01.01 00:05:07 USharpVideo (WannaDance) Started video: https://api.udon.dance/Api/Songs/play?id=3
2026.01.01 00:05:08 [VideoQueueManager] PlayQueueVideo: index = 0, userData = {"songId":3}
`
	if err := os.WriteFile(path, []byte(events), 0600); err != nil {
		t.Fatal(err)
	}
	s := summary{Lead: map[string]int{}, RetryStart: map[int]int{}}
	if err := scan(path, &s); err != nil {
		t.Fatal(err)
	}
	if s.AtHead != 1 || s.Missing != 1 || s.Lead["below500"] != 1 || s.HeadChanges != 1 || s.Retry != 2 || s.RetryStart[3] != 1 || len(s.RetryStart) != 1 {
		t.Fatalf("unexpected aggregation: %+v", s)
	}
}
