package console

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestBatchLeavesQueueRunning(t *testing.T) {
	c := testConsole(t)
	if err := os.MkdirAll(c.settings.VRChatLogDir, 0700); err != nil {
		t.Fatal(err)
	}
	requested := make(chan struct{})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(requested)
		<-r.Context().Done()
	}))
	defer api.Close()
	defer c.Close()
	c.apiBase = api.URL
	c.catalogURL = api.URL
	c.client.Transport = http.DefaultTransport
	if err := c.start(); err != nil {
		t.Fatal(err)
	}
	queueDone := queueDoneForTest(&c.queue)
	if err := c.startBatch(); err != nil {
		t.Fatal(err)
	}
	<-requested
	c.mu.Lock()
	batch, queue := c.batch.Running, c.queue.snapshot().Running
	c.mu.Unlock()
	if !batch || !queue {
		t.Fatal("batch interrupted queue")
	}
	c.mu.Lock()
	done := c.batchDone
	c.mu.Unlock()
	postTaskAction(t, c, "batch/cancel")
	<-done
	c.mu.Lock()
	batch, queue = c.batch.Running, c.queue.snapshot().Running
	c.mu.Unlock()
	if batch || !queue || queueDoneForTest(&c.queue) != queueDone {
		t.Fatal("batch cancellation interrupted queue")
	}
}

func TestBatchDoesNotChangeQueueLifecycle(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		for _, outcome := range []string{"cancel", "complete", "failure", "cdn-stop", "close"} {
			name := outcome + "/queue-off"
			if enabled {
				name = outcome + "/queue-on"
			}
			t.Run(name, func(t *testing.T) {
				c := testConsole(t)
				if err := os.MkdirAll(c.settings.VRChatLogDir, 0700); err != nil {
					t.Fatal(err)
				}
				const body = "trusted"
				songs := map[int]string{1: body}
				requested, release := make(chan struct{}), make(chan struct{})
				api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if outcome == "complete" {
						if r.URL.Path != "/" {
							t.Errorf("unexpected request for cached song: %s", r.URL.Path)
							w.WriteHeader(http.StatusNotFound)
							return
						}
						writeTestCatalog(w, songs)
						return
					}
					close(requested)
					select {
					case <-r.Context().Done():
					case <-release:
						w.WriteHeader(http.StatusServiceUnavailable)
					}
				}))
				defer api.Close()
				defer c.Close()
				c.apiBase = api.URL
				c.catalogURL = api.URL
				c.client.Transport = http.DefaultTransport
				if outcome == "complete" {
					c.settings.VideoStorageMode = "unlimited"
					seedTestMedia(t, c, songs)
					if err := os.WriteFile(fixtureVideoPath(testStorageRoot(c.settings), "1", body), []byte(body), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if enabled {
					if err := c.start(); err != nil {
						t.Fatal(err)
					}
				}
				queueDone := queueDoneForTest(&c.queue)
				if err := c.startBatch(); err != nil {
					t.Fatal(err)
				}
				c.mu.Lock()
				done := c.batchDone
				c.mu.Unlock()
				if outcome != "complete" {
					select {
					case <-requested:
					case <-time.After(5 * time.Second):
						t.Fatal("batch did not request catalog")
					}
					switch outcome {
					case "failure":
						close(release)
					case "close":
						if err := c.Close(); err != nil {
							t.Fatal(err)
						}
					default:
						if outcome == "cdn-stop" {
							if err := c.stop(); err != nil {
								t.Fatal(err)
							}
						}
						postTaskAction(t, c, "batch/cancel")
					}
				}
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					t.Fatal("batch did not finish")
				}
				c.mu.Lock()
				defer c.mu.Unlock()
				if outcome == "complete" && (c.batch.Checked != 1 || c.batch.Hits != 1 || c.batch.Downloaded != 0 || c.batch.Failed != 0) {
					t.Fatalf("expected one cache hit: %+v", c.batch)
				}
				wantRunning := enabled && outcome != "cdn-stop" && outcome != "close"
				if c.queue.snapshot().Running != wantRunning || c.batch.Running {
					t.Fatalf("queue running=%v, want %v; batch running=%v", c.queue.snapshot().Running, wantRunning, c.batch.Running)
				}
				if wantRunning && queueDoneForTest(&c.queue) != queueDone {
					t.Fatal("batch restarted the queue log reader")
				}
			})
		}
	}
}

func postTaskAction(t *testing.T, c *Console, action string) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "http://"+c.address+"/api/"+action, nil)
	r.Header.Set("X-SWD-Token", c.token)
	w := httptest.NewRecorder()
	c.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", action, w.Code, w.Body.String())
	}
}
