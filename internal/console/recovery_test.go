package console

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"still-wanna-dance/internal/desktop"
)

func TestWebUIDefaultPortHostAndOrigin(t *testing.T) {
	c := testConsole(t)
	c.address = desktop.Address
	view, err := NewRecovery(desktop.Address, desktop.Identity{}, "configuration invalid")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close(t.Context())
	for _, tc := range []struct {
		handler http.Handler
		token   string
	}{{c, c.token}, {view, view.token}} {
		for host, want := range map[string]int{
			"127.83.87.68": 200, "127.83.87.68:80": 200,
			"127.83.87.68:8080": 403, "api.udon.dance": 403, "127.115.119.100": 403,
		} {
			w := httptest.NewRecorder()
			tc.handler.ServeHTTP(w, httptest.NewRequest("GET", "http://"+host+"/", nil))
			if w.Code != want {
				t.Errorf("%T Host %q: got %d, want %d", tc.handler, host, w.Code, want)
			}
		}
		for _, origin := range []string{"http://api.udon.dance", "http://127.83.87.68:81", "https://127.83.87.68", "http://127.83.87.68"} {
			req := httptest.NewRequest("POST", "http://127.83.87.68/api/exit", strings.NewReader("{}"))
			req.Header.Set("X-SWD-Token", tc.token)
			req.Header.Set("Origin", origin)
			w := httptest.NewRecorder()
			tc.handler.ServeHTTP(w, req)
			want := http.StatusForbidden
			if origin == "http://127.83.87.68" {
				want = http.StatusOK
			}
			if w.Code != want {
				t.Errorf("%T Origin %q: got %d, want %d", tc.handler, origin, w.Code, want)
			}
		}
	}
}

func TestRecoveryServesEmbeddedUIWithoutBusinessAccess(t *testing.T) {
	view, err := NewRecovery("127.0.0.1:12345", desktop.Identity{}, "configuration invalid")
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, token, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:12345"+path, strings.NewReader(`{}`))
		req.Header.Set("X-SWD-Token", token)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		view.ServeHTTP(w, req)
		return w
	}
	page := request("GET", "/", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), `"recovery":{"reason":"configuration invalid"}`) || !strings.Contains(page.Body.String(), `name="swd-token"`) {
		t.Fatalf("recovery page unavailable: %d %s", page.Code, page.Body.String())
	}
	if w := request("GET", "/api/status", "", ""); w.Code != http.StatusServiceUnavailable {
		t.Fatal("invalid settings presented as active", w.Code)
	}
	if w := request("POST", "/api/activation/enable", view.token, ""); w.Code != http.StatusServiceUnavailable {
		t.Fatal("recovery admitted a business mutation", w.Code)
	}
	if w := request("POST", "/api/exit", "wrong", ""); w.Code != http.StatusForbidden {
		t.Fatal("exit accepted an invalid token", w.Code)
	}
	if w := request("POST", "/api/exit", view.token, "http://example.invalid"); w.Code != http.StatusForbidden {
		t.Fatal("exit accepted another origin", w.Code)
	}
	if w := request("POST", "/api/exit", view.token, "http://127.0.0.1:12345"); w.Code != 200 {
		t.Fatal("recovery could not exit", w.Code, w.Body.String())
	}
	select {
	case <-view.ShutdownRequested():
	default:
		t.Fatal("exit was not delivered to the owner")
	}
	badHost := httptest.NewRequest("GET", "http://example.invalid/", nil)
	w := httptest.NewRecorder()
	view.ServeHTTP(w, badHost)
	if w.Code != http.StatusForbidden {
		t.Fatal("recovery accepted another host", w.Code)
	}
}

func TestRecoveryExitsAfterLastClientLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		view, err := NewRecovery("127.0.0.1:12345", desktop.Identity{}, "configuration invalid")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go view.ExitWhenUnattended(ctx, time.Minute)
		attach := func() context.Context {
			client, stop := context.WithCancel(ctx)
			if !view.lifecycle.attach(client, stop) {
				t.Fatal("could not attach recovery client")
			}
			synctest.Wait()
			return client
		}
		assertRunning := func() {
			t.Helper()
			synctest.Wait()
			select {
			case <-view.ShutdownRequested():
				t.Fatal("recovery exited while attended or before grace expired")
			default:
			}
		}
		first, second := attach(), attach()
		time.Sleep(2 * time.Minute)
		assertRunning()
		view.lifecycle.detach(first)
		time.Sleep(2 * time.Minute)
		assertRunning()
		view.lifecycle.detach(second)
		synctest.Wait()
		time.Sleep(59 * time.Second)
		assertRunning()
		// A refresh or reopening the page cancels the old deadline.
		reopened := attach()
		time.Sleep(2 * time.Minute)
		assertRunning()
		view.lifecycle.detach(reopened)
		synctest.Wait()
		time.Sleep(59 * time.Second)
		assertRunning()
		time.Sleep(time.Second)
		synctest.Wait()
		select {
		case <-view.ShutdownRequested():
		default:
			t.Fatal("unattended recovery remained running")
		}
	})
}

func TestRecoveryExitsIfBrowserNeverConnects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		view, err := NewRecovery("127.0.0.1:12345", desktop.Identity{}, "configuration invalid")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go view.ExitWhenUnattended(ctx, time.Minute)
		synctest.Wait()
		time.Sleep(time.Minute)
		synctest.Wait()
		select {
		case <-view.ShutdownRequested():
		default:
			t.Fatal("recovery remained running without any browser")
		}
	})
}
