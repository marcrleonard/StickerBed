//go:build usb

package cutterusb

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/gousb"
)

// Available reports whether this build can talk to a cutter over USB. It
// needs libusb, through cgo and the "usb" build tag.
const Available = true

type libusbDevice struct {
	ctx  *gousb.Context
	dev  *gousb.Device
	cfg  *gousb.Config
	intf *gousb.Interface
	out  *gousb.OutEndpoint
	in   *gousb.InEndpoint
	info Info
}

// Open opens the first Silhouette cutter on the USB bus, claiming the
// interface with a bulk endpoint each way, as silhouette.js does.
func Open() (Device, error) {
	uctx := gousb.NewContext()
	devs, err := uctx.OpenDevices(func(d *gousb.DeviceDesc) bool { return d.Vendor == VendorGraphtec })
	if len(devs) == 0 {
		uctx.Close()
		if err != nil {
			return nil, errorf("look for a cutter", err)
		}
		return nil, ErrNoCutter
	}
	for _, extra := range devs[1:] {
		extra.Close()
	}
	d := &libusbDevice{ctx: uctx, dev: devs[0]}
	if err := d.claim(); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

func (d *libusbDevice) claim() error {
	// Linux lets a kernel driver hold the interface; macOS ignores this.
	_ = d.dev.SetAutoDetach(true)
	d.info.ProductID = uint16(d.dev.Desc.Product)
	if name, err := d.dev.Product(); err == nil {
		d.info.Product = name
	}
	num, err := d.dev.ActiveConfigNum()
	if err != nil || num == 0 {
		num = 1
	}
	if d.cfg, err = d.dev.Config(num); err != nil {
		return errorf("choose the cutter's configuration", err)
	}
	for _, iface := range d.cfg.Desc.Interfaces {
		if len(iface.AltSettings) == 0 {
			continue
		}
		alt := iface.AltSettings[0]
		out, in := -1, -1
		eps := ""
		for _, ep := range alt.Endpoints {
			eps += fmt.Sprintf(" %s", ep)
			if ep.TransferType != gousb.TransferTypeBulk {
				continue
			}
			if ep.Direction == gousb.EndpointDirectionOut && out < 0 {
				out = ep.Number
			}
			if ep.Direction == gousb.EndpointDirectionIn && in < 0 {
				in = ep.Number
			}
		}
		d.info.Log = append(d.info.Log, fmt.Sprintf("interface %d: class %s, endpoints:%s", iface.Number, alt.Class, eps))
		if out < 0 || in < 0 {
			continue
		}
		if d.intf, err = d.cfg.Interface(iface.Number, alt.Alternate); err != nil {
			return errorf("claim the cutter's interface", err)
		}
		if d.out, err = d.intf.OutEndpoint(out); err != nil {
			return errorf("open the cutter's out endpoint", err)
		}
		if d.in, err = d.intf.InEndpoint(in); err != nil {
			return errorf("open the cutter's in endpoint", err)
		}
		d.info.Log = append(d.info.Log, fmt.Sprintf("claimed interface %d, out #%d, in #%d", iface.Number, out, in))
		return nil
	}
	return errors.New("this cutter has no interface Stickerbed knows how to talk to")
}

func (d *libusbDevice) Info() Info { return d.info }

func (d *libusbDevice) Write(ctx context.Context, b []byte) error {
	n, err := d.out.WriteContext(ctx, b)
	if err != nil {
		return usbError("write to the cutter", err)
	}
	if n != len(b) {
		return fmt.Errorf("the cutter took %d of %d bytes", n, len(b))
	}
	return nil
}

func (d *libusbDevice) Read(ctx context.Context, max int) ([]byte, error) {
	// Reads should be a whole number of packets, or a long answer could
	// overflow the buffer.
	size := d.in.Desc.MaxPacketSize
	if size <= 0 {
		size = 64
	}
	buf := make([]byte, (max+size-1)/size*size)
	n, err := d.in.ReadContext(ctx, buf)
	if err != nil {
		if ctx.Err() != nil && n == 0 {
			return nil, ErrTimeout
		}
		if n == 0 {
			return nil, usbError("read from the cutter", err)
		}
	}
	return buf[:n], nil
}

func (d *libusbDevice) Close() error {
	if d.intf != nil {
		d.intf.Close()
	}
	if d.cfg != nil {
		_ = d.cfg.Close()
	}
	if d.dev != nil {
		_ = d.dev.Close()
	}
	return d.ctx.Close()
}

// usbError turns libusb's "no device" into ErrDisconnected.
func usbError(what string, err error) error {
	if errors.Is(err, gousb.ErrorNoDevice) || errors.Is(err, gousb.TransferNoDevice) {
		return ErrDisconnected
	}
	return errorf(what, err)
}
