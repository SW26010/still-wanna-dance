// Package vrtoast submits transient notifications through the desktop's SteamVR panel.
package vrtoast

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	ErrUnavailable = errors.New("vrtoast: panel unavailable")
	ErrBusy        = errors.New("vrtoast: waiting for previous notification")
)

// Sender belongs to one dashboard supervisor. Its zero value is disconnected.
type Sender struct {
	mu      sync.Mutex
	panel   io.Writer
	pending chan error
}

// SetPanel attaches the registered panel. The supervisor detaches it with
// nil after its output has drained, before starting a replacement.
func (s *Sender) SetPanel(panel io.Writer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.panel = panel
	if s.pending != nil {
		s.pending <- ErrUnavailable
		s.pending = nil
	}
}

// Result delivers the panel's CreateNotification result.
func (s *Sender) Result(code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != nil {
		var err error
		if code != 0 {
			err = fmt.Errorf("vrtoast: CreateNotification failed (code %d)", code)
		}
		s.pending <- err
		s.pending = nil
	}
}

// Show waits for OpenVR acceptance, not visibility. Call off UI and playback
// threads. Only one request can be in flight. No queue survives a disconnect.
func (s *Sender) Show(title, body string) error {
	title = line(title)
	if title == "" {
		return errors.New("vrtoast: missing title")
	}
	if body = line(body); body != "" {
		title += "\n" + body
	}
	s.mu.Lock()
	if s.panel == nil {
		s.mu.Unlock()
		return ErrUnavailable
	}
	if s.pending != nil {
		s.mu.Unlock()
		return ErrBusy
	}
	reply := make(chan error, 1)
	s.pending = reply
	panel := s.panel
	s.mu.Unlock()

	// One fixed-size, NUL-padded OpenVR text buffer per request.
	var frame [256]byte
	text := title[:min(len(title), len(frame)-1)]
	for !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	copy(frame[:], strings.TrimSpace(text))
	if n, err := panel.Write(frame[:]); err != nil || n != len(frame) {
		s.mu.Lock()
		if s.pending == reply {
			// A partial write loses framing. Wait for a new panel.
			s.panel, s.pending = nil, nil
		}
		s.mu.Unlock()
		if err == nil {
			err = io.ErrShortWrite
		}
		return err
	}
	select {
	case err := <-reply:
		return err
	case <-time.After(2 * time.Second):
		// Keep the slot until the late result or disconnect. It must never
		// satisfy the next call.
		return errors.New("vrtoast: panel response timed out")
	}
}

func line(text string) string {
	text = strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", " "), "�")
	return strings.Join(strings.Fields(text), " ")
}
