package vrtoast

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
)

type writer func([]byte) (int, error)

func (f writer) Write(p []byte) (int, error) { return f(p) }

func TestShow(t *testing.T) {
	var s Sender
	if err := s.Show(" \n\x00", "body"); err == nil || errors.Is(err, ErrUnavailable) {
		t.Fatalf("blank title: %v", err)
	}
	if err := s.Show("title", ""); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("disconnected: %v", err)
	}
	for _, tc := range []struct{ title, body, want string }{
		{"标题", "", "标题"},
		{" A\r\nB ", "中文\x00😺\n<&>", "A B\n中文 😺 <&>"},
		{"abc", strings.Repeat("歌", 84), "abc\n" + strings.Repeat("歌", 83)},
		{strings.Repeat("中", 85), "body", strings.Repeat("中", 85)},
		{strings.Repeat("x", 253), "歌", strings.Repeat("x", 253)},
	} {
		s.SetPanel(writer(func(p []byte) (int, error) {
			if len(p) != 256 || p[255] != 0 || string(bytes.TrimRight(p, "\x00")) != tc.want {
				t.Fatalf("unexpected notification %q", p)
			}
			s.Result(0)
			return len(p), nil
		}))
		if err := s.Show(tc.title, tc.body); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTimeoutDisconnectAndReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var s Sender
		var pipe bytes.Buffer
		s.SetPanel(&pipe)
		if err := s.Show("first", ""); err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("timeout: %v", err)
		}
		if err := s.Show("second", ""); !errors.Is(err, ErrBusy) || pipe.Len() != 256 {
			t.Fatalf("pending: %v, bytes: %d", err, pipe.Len())
		}
		s.Result(0) // Late acknowledgement must not complete the next call.
		done := make(chan error, 1)
		go func() { done <- s.Show("third", "") }()
		synctest.Wait()
		s.SetPanel(nil)
		if err := <-done; !errors.Is(err, ErrUnavailable) || pipe.Len() != 512 {
			t.Fatalf("disconnect: %v, bytes: %d", err, pipe.Len())
		}
		s.SetPanel(writer(func(p []byte) (int, error) {
			s.Result(101)
			return len(p), nil
		}))
		if err := s.Show("fourth", ""); err == nil || !strings.Contains(err.Error(), "101") {
			t.Fatalf("rejection: %v", err)
		}
	})
}

func TestShortWriteDetachesPanel(t *testing.T) {
	var s Sender
	s.SetPanel(writer(func([]byte) (int, error) { return 1, nil }))
	if err := s.Show("title", ""); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal(err)
	}
	if err := s.Show("title", ""); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}
