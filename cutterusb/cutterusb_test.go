package cutterusb

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestBridgeWithFake(t *testing.T) {
	f := NewFake()
	b := NewBridge(f.Opener())
	ctx := context.Background()
	if err := b.Write(ctx, []byte("FG\x03")); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("write before open: got %v, want ErrNotOpen", err)
	}
	info, err := b.Open()
	if err != nil || info.ProductID != 0x1139 {
		t.Fatalf("open: %+v, %v", info, err)
	}
	// A command split across two writes is still one command.
	if err := b.Write(ctx, []byte("F")); err != nil {
		t.Fatal(err)
	}
	if err := b.Write(ctx, []byte("G\x03M10,20\x03D30,40\x03D50,60\x03")); err != nil {
		t.Fatal(err)
	}
	got, err := b.Read(ctx, 64, time.Second)
	if err != nil || string(got) != "CAMEO 4 PRO V1.30\x03" {
		t.Fatalf("read: %q, %v", got, err)
	}
	if _, err := b.Read(ctx, 64, 20*time.Millisecond); !errors.Is(err, ErrTimeout) {
		t.Fatalf("read with nothing to say: got %v, want ErrTimeout", err)
	}
	if err := b.Write(ctx, []byte{0x1b, 0x05}); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.Read(ctx, 64, time.Second); string(got) != "    0\x03" {
		t.Fatalf("status: %q", got)
	}
	if m, c := f.Counts(); m != 1 || c != 2 {
		t.Errorf("moves, cuts = %d, %d; want 1, 2", m, c)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.Write(ctx, []byte("FG\x03")); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("write after close: got %v, want ErrNotOpen", err)
	}
}

// gone is a cutter that has been unplugged.
type gone struct{ closed bool }

func (g *gone) Info() Info                                { return Info{} }
func (g *gone) Write(context.Context, []byte) error       { return ErrDisconnected }
func (g *gone) Read(context.Context, int) ([]byte, error) { return nil, ErrDisconnected }
func (g *gone) Close() error                              { g.closed = true; return nil }

func TestBridgeForgetsAnUnpluggedCutter(t *testing.T) {
	g := &gone{}
	b := NewBridge(func() (Device, error) { return g, nil })
	if _, err := b.Open(); err != nil {
		t.Fatal(err)
	}
	if err := b.Write(context.Background(), []byte("x")); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("got %v, want ErrDisconnected", err)
	}
	if !g.closed {
		t.Error("the unplugged cutter wasn't closed")
	}
	if err := b.Write(context.Background(), []byte("x")); !errors.Is(err, ErrNotOpen) {
		t.Errorf("after unplugging: got %v, want ErrNotOpen", err)
	}
}
