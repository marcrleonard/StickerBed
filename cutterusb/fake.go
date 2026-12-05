package cutterusb

import (
	"bytes"
	"context"
	"strings"
	"sync"
)

// Fake is a pretend Cameo 4 Pro that answers the questions silhouette.js
// asks, so the whole native path can be tried without a cutter: in tests,
// and in the desktop app with STICKERBED_FAKE_CUTTER=1. It cuts nothing;
// it counts the moves and cuts it was sent.
type Fake struct {
	mu      sync.Mutex
	answers chan []byte
	pending []byte // bytes of a command not yet ended by ETX
	closed  bool

	Commands []string // every command received, in order
	Moves    int      // M commands
	Cuts     int      // D commands
}

// NewFake makes a pretend cutter, ready to open.
func NewFake() *Fake { return &Fake{answers: make(chan []byte, 64)} }

// Opener returns an Opener that hands out this pretend cutter.
func (f *Fake) Opener() Opener {
	return func() (Device, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.closed = false
		return f, nil
	}
}

func (f *Fake) Info() Info {
	return Info{ProductID: 0x1139, Product: "CAMEO 4 PRO", Log: []string{"pretend cutter: nothing will be cut"}}
}

func (f *Fake) Write(ctx context.Context, b []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return ErrNotOpen
	}
	data := append(f.pending, b...)
	f.pending = nil
	for len(data) > 0 {
		if data[0] == 0x1b && len(data) > 1 { // ESC and a code
			f.escape(data[1])
			data = data[2:]
			continue
		}
		end := bytes.IndexByte(data, 0x03)
		if end < 0 {
			f.pending = append([]byte(nil), data...)
			break
		}
		f.command(string(data[:end]))
		data = data[end+1:]
	}
	return nil
}

func (f *Fake) escape(code byte) {
	switch code {
	case 0x05: // ENQ: status, 0 is ready
		f.answer("    0")
	case 0x15: // NAK: tools in each holder; 1 is a ratchet blade
		f.answer("    1,    0")
	}
}

func (f *Fake) command(c string) {
	f.Commands = append(f.Commands, c)
	switch {
	case c == "FG":
		f.answer("CAMEO 4 PRO V1.30")
	case c == "TB71" || c == "FA":
		f.answer("    0,    0")
	case strings.HasPrefix(c, "TB123"): // look for marks: 0 is found
		f.answer("    0")
	case strings.HasPrefix(c, "M"):
		f.Moves++
	case strings.HasPrefix(c, "D"):
		f.Cuts++
	}
}

func (f *Fake) answer(s string) {
	select {
	case f.answers <- []byte(s + "\x03"):
	default: // nobody is reading; a real cutter would drop it too
	}
}

func (f *Fake) Read(ctx context.Context, max int) ([]byte, error) {
	select {
	case a := <-f.answers:
		if len(a) > max {
			a = a[:max]
		}
		return a, nil
	case <-ctx.Done():
		return nil, ErrTimeout
	}
}

func (f *Fake) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

// Counts returns how many moves and cuts the pretend cutter was sent.
func (f *Fake) Counts() (moves, cuts int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Moves, f.Cuts
}
