// Package cutterusb talks to a Silhouette cutter over USB from Go, for the
// desktop app. On the website, silhouette.js uses WebUSB, which only
// Chromium browsers have; the desktop app's window is Safari's engine, so
// there the page sends the same bytes through the app's own server
// (web/desktop.go), which passes them to a Device from here. The GPGL
// commands are all built in silhouette.js; this package only moves bytes.
package cutterusb

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// VendorGraphtec is the USB vendor ID of Silhouette's cutters.
const VendorGraphtec = 0x0b4d

var (
	// ErrNoCutter means no Silhouette cutter is plugged in and on.
	ErrNoCutter = errors.New("no Silhouette cutter is connected")
	// ErrDisconnected means the cutter went away: unplugged or switched off.
	ErrDisconnected = errors.New("the cutter was unplugged or switched off")
	// ErrTimeout means a read got no answer in time. Not a failure: the
	// cutter only answers some commands.
	ErrTimeout = errors.New("no answer from the cutter")
	// ErrNotOpen means nothing has been opened yet.
	ErrNotOpen = errors.New("no cutter is open")
)

// Info describes an open cutter, as the page shows it.
type Info struct {
	ProductID uint16 `json:"productId"`
	Product   string `json:"productName"`
	// Log lines describing the interfaces found, for the page's log.
	Log []string `json:"log"`
}

// Device is an open cutter.
type Device interface {
	Info() Info
	// Write sends bytes, all of them or an error.
	Write(ctx context.Context, b []byte) error
	// Read waits for up to max bytes until ctx ends, returning ErrTimeout
	// then.
	Read(ctx context.Context, max int) ([]byte, error)
	Close() error
}

// Opener opens the first cutter it finds.
type Opener func() (Device, error)

// Bridge holds the one cutter the page is talking to.
type Bridge struct {
	open Opener

	mu  sync.Mutex
	dev Device
}

// NewBridge makes a bridge that opens cutters with open.
func NewBridge(open Opener) *Bridge { return &Bridge{open: open} }

// Open opens a cutter, closing any open one first, so pressing Connect
// again starts afresh.
func (b *Bridge) Open() (Info, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dev != nil {
		_ = b.dev.Close()
		b.dev = nil
	}
	d, err := b.open()
	if err != nil {
		return Info{}, err
	}
	b.dev = d
	return d.Info(), nil
}

func (b *Bridge) device() (Device, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dev == nil {
		return nil, ErrNotOpen
	}
	return b.dev, nil
}

// Write sends bytes to the open cutter.
func (b *Bridge) Write(ctx context.Context, p []byte) error {
	d, err := b.device()
	if err != nil {
		return err
	}
	return b.check(d, d.Write(ctx, p))
}

// Read waits up to timeout for an answer.
func (b *Bridge) Read(ctx context.Context, max int, timeout time.Duration) ([]byte, error) {
	d, err := b.device()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	p, err := d.Read(ctx, max)
	return p, b.check(d, err)
}

// Close closes the open cutter, if any.
func (b *Bridge) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dev == nil {
		return nil
	}
	err := b.dev.Close()
	b.dev = nil
	return err
}

// check forgets a cutter that went away, so the next Connect opens it
// afresh.
func (b *Bridge) check(d Device, err error) error {
	if errors.Is(err, ErrDisconnected) {
		b.mu.Lock()
		if b.dev == d {
			_ = d.Close()
			b.dev = nil
		}
		b.mu.Unlock()
	}
	return err
}

// MaxRead is the largest read the page may ask for; the cutter's answers
// are a few dozen bytes.
const MaxRead = 4096

// errorf wraps an error from the USB library with what was being done.
func errorf(what string, err error) error { return fmt.Errorf("%s: %w", what, err) }
