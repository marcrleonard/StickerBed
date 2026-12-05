//go:build usb && cgo && (darwin || linux)

package cutterusb

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/marcrleonard/stickerbed/cutterusb/internal/libusb"
)

// Available reports whether this build can talk to a cutter over USB. It
// needs the "usb" build tag and cgo; libusb is built from its source
// (internal/libusb), so nothing needs installing.
const Available = true

// poll is how long one USB transfer waits before checking whether the
// caller has given up.
const poll = 200 * time.Millisecond

type libusbDevice struct {
	dev  *libusb.Device
	info Info
}

// Open opens the first Silhouette cutter on the USB bus, claiming the
// interface with a bulk endpoint each way, as silhouette.js does.
func Open() (Device, error) {
	dev, err := libusb.OpenVendor(VendorGraphtec)
	if errors.Is(err, libusb.ErrNotFound) {
		return nil, ErrNoCutter
	}
	if err != nil {
		return nil, errorf("open the cutter", err)
	}
	return &libusbDevice{dev: dev, info: Info{ProductID: dev.ProductID, Product: dev.Product, Log: dev.Log}}, nil
}

func (d *libusbDevice) Info() Info { return d.info }

// Write sends b, a piece at a time between checks on ctx.
func (d *libusbDevice) Write(ctx context.Context, b []byte) error {
	for sent := 0; sent < len(b); {
		n, err := d.dev.Write(b[sent:], poll)
		sent += n
		switch {
		case err == nil, errors.Is(err, libusb.ErrTimeout):
		default:
			return usbError("write to the cutter", err)
		}
		if sent < len(b) && ctx.Err() != nil {
			return fmt.Errorf("the cutter took %d of %d bytes: %w", sent, len(b), ctx.Err())
		}
	}
	return nil
}

// Read waits for an answer of up to max bytes until ctx ends.
func (d *libusbDevice) Read(ctx context.Context, max int) ([]byte, error) {
	// Reads should be a whole number of packets, or a long answer could
	// overflow the buffer.
	size := d.dev.InSize
	buf := make([]byte, (max+size-1)/size*size)
	for {
		n, err := d.dev.Read(buf, poll)
		if n > 0 {
			return buf[:n], nil
		}
		if err != nil && !errors.Is(err, libusb.ErrTimeout) {
			return nil, usbError("read from the cutter", err)
		}
		if ctx.Err() != nil {
			return nil, ErrTimeout
		}
	}
}

func (d *libusbDevice) Close() error { return d.dev.Close() }

// usbError turns libusb's "no device" into ErrDisconnected.
func usbError(what string, err error) error {
	if errors.Is(err, libusb.ErrNoDevice) {
		return ErrDisconnected
	}
	return errorf(what, err)
}
