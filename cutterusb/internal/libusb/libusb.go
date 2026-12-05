//go:build darwin || linux

// Package libusb is libusb 1.0.29 (LGPL-2.1-or-later, see COPYING), built
// from its source here by cgo, with the little the cutter link needs from
// it: find a device by vendor, claim the interface with a bulk endpoint
// each way, and move bytes. Building it needs only a C compiler: no
// libusb installed and no pkg-config.
//
// The C files are libusb's own, unchanged but for a build constraint on
// their first line; config.h stands in for the one its configure script
// writes. To update, copy the same files from a newer release.
package libusb

/*
#cgo CFLAGS: -I${SRCDIR} -fvisibility=hidden -Wno-deprecated-declarations
#cgo darwin LDFLAGS: -framework IOKit -framework CoreFoundation -framework Security -lobjc
#cgo linux LDFLAGS: -lpthread

#include <stdlib.h>
#include <string.h>
#include <stdio.h>
#include "libusb.h"

// sb_open opens the first device from vendor, or returns
// LIBUSB_ERROR_NOT_FOUND. It fills in its product ID and name.
static int sb_open(libusb_context *ctx, uint16_t vendor, libusb_device_handle **out,
		uint16_t *product, char *name, int name_len) {
	libusb_device **list;
	ssize_t n = libusb_get_device_list(ctx, &list);
	if (n < 0) return (int)n;
	int err = LIBUSB_ERROR_NOT_FOUND;
	for (ssize_t i = 0; i < n; i++) {
		struct libusb_device_descriptor desc;
		if (libusb_get_device_descriptor(list[i], &desc) != 0 || desc.idVendor != vendor) continue;
		err = libusb_open(list[i], out);
		if (err != 0) continue;
		*product = desc.idProduct;
		name[0] = 0;
		if (desc.iProduct) {
			int got = libusb_get_string_descriptor_ascii(*out, desc.iProduct, (unsigned char *)name, name_len - 1);
			name[got > 0 ? got : 0] = 0;
		}
		break;
	}
	libusb_free_device_list(list, 1);
	return err;
}

// sb_find_bulk finds the first interface (in its first alternate setting)
// with a bulk endpoint each way, describing every interface in log.
static int sb_find_bulk(libusb_device_handle *h, int *iface, int *alt,
		unsigned char *out_ep, unsigned char *in_ep, int *in_size, char *log, int log_len) {
	struct libusb_config_descriptor *cfg;
	int err = libusb_get_active_config_descriptor(libusb_get_device(h), &cfg);
	if (err != 0) err = libusb_get_config_descriptor(libusb_get_device(h), 0, &cfg);
	if (err != 0) return err;
	int used = 0;
	log[0] = 0;
	err = LIBUSB_ERROR_NOT_FOUND;
	for (int i = 0; i < cfg->bNumInterfaces; i++) {
		if (cfg->interface[i].num_altsetting == 0) continue;
		const struct libusb_interface_descriptor *d = &cfg->interface[i].altsetting[0];
		int out = -1, in = -1, size = 64;
		if (used < log_len)
			used += snprintf(log + used, log_len - used, "interface %d: class %d, endpoints:", d->bInterfaceNumber, d->bInterfaceClass);
		for (int e = 0; e < d->bNumEndpoints; e++) {
			const struct libusb_endpoint_descriptor *ep = &d->endpoint[e];
			int type = ep->bmAttributes & LIBUSB_TRANSFER_TYPE_MASK;
			if (used < log_len)
				used += snprintf(log + used, log_len - used, " 0x%02x(type %d)", ep->bEndpointAddress, type);
			if (type != LIBUSB_TRANSFER_TYPE_BULK) continue;
			if ((ep->bEndpointAddress & LIBUSB_ENDPOINT_IN) && in < 0) {
				in = ep->bEndpointAddress;
				if (ep->wMaxPacketSize > 0) size = ep->wMaxPacketSize;
			} else if (!(ep->bEndpointAddress & LIBUSB_ENDPOINT_IN) && out < 0) {
				out = ep->bEndpointAddress;
			}
		}
		if (used < log_len) used += snprintf(log + used, log_len - used, "\n");
		if (out >= 0 && in >= 0 && err != 0) {
			*iface = d->bInterfaceNumber;
			*alt = d->bAlternateSetting;
			*out_ep = out;
			*in_ep = in;
			*in_size = size;
			err = 0;
		}
	}
	libusb_free_config_descriptor(cfg);
	return err;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unsafe"
)

// Error is a libusb error code.
type Error int

func (e Error) Error() string { return "libusb: " + C.GoString(C.libusb_strerror(C.int(e))) }

// The errors callers act on.
const (
	ErrNotFound Error = C.LIBUSB_ERROR_NOT_FOUND
	ErrNoDevice Error = C.LIBUSB_ERROR_NO_DEVICE
	ErrTimeout  Error = C.LIBUSB_ERROR_TIMEOUT
)

func check(rc C.int) error {
	if rc < 0 {
		return Error(rc)
	}
	return nil
}

// Device is an opened device with its bulk interface claimed.
type Device struct {
	ctx    *C.libusb_context
	h      *C.libusb_device_handle
	iface  C.int
	out    C.uchar
	in     C.uchar
	InSize int // the in endpoint's largest packet

	ProductID uint16
	Product   string
	// Log describes the device's interfaces and what was claimed.
	Log []string
}

// OpenVendor opens the first device from vendor and claims its first
// interface with a bulk endpoint each way. It returns ErrNotFound when
// there's no such device.
func OpenVendor(vendor uint16) (*Device, error) {
	d := &Device{}
	if err := check(C.libusb_init(&d.ctx)); err != nil {
		return nil, fmt.Errorf("start libusb: %w", err)
	}
	var product C.uint16_t
	name := make([]byte, 256)
	if err := check(C.sb_open(d.ctx, C.uint16_t(vendor), &d.h, &product,
		(*C.char)(unsafe.Pointer(&name[0])), C.int(len(name)))); err != nil {
		C.libusb_exit(d.ctx)
		return nil, err
	}
	d.ProductID = uint16(product)
	d.Product = C.GoString((*C.char)(unsafe.Pointer(&name[0])))
	// Linux lets a kernel driver hold the interface; elsewhere this is
	// unsupported, which is fine.
	_ = C.libusb_set_auto_detach_kernel_driver(d.h, 1)

	var alt, inSize C.int
	logBuf := make([]byte, 2048)
	err := check(C.sb_find_bulk(d.h, &d.iface, &alt, &d.out, &d.in, &inSize,
		(*C.char)(unsafe.Pointer(&logBuf[0])), C.int(len(logBuf))))
	for _, line := range strings.Split(C.GoString((*C.char)(unsafe.Pointer(&logBuf[0]))), "\n") {
		if line != "" {
			d.Log = append(d.Log, line)
		}
	}
	if errors.Is(err, ErrNotFound) {
		d.closeHandle()
		return nil, errors.New("this cutter has no interface Stickerbed knows how to talk to")
	}
	if err != nil {
		d.closeHandle()
		return nil, fmt.Errorf("read the cutter's configuration: %w", err)
	}
	if err := check(C.libusb_claim_interface(d.h, d.iface)); err != nil {
		d.closeHandle()
		return nil, fmt.Errorf("claim the cutter's interface: %w", err)
	}
	if alt != 0 {
		_ = C.libusb_set_interface_alt_setting(d.h, d.iface, alt)
	}
	d.InSize = int(inSize)
	d.Log = append(d.Log, fmt.Sprintf("claimed interface %d, out 0x%02x, in 0x%02x", int(d.iface), int(d.out), int(d.in)))
	return d, nil
}

// bulk moves bytes over an endpoint, waiting at most timeout. It returns
// how many moved, which can be some even when it times out.
func (d *Device) bulk(ep C.uchar, b []byte, timeout time.Duration) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	// The buffer must not move while C has it, so use C memory.
	buf := C.malloc(C.size_t(len(b)))
	defer C.free(buf)
	if ep&C.LIBUSB_ENDPOINT_IN == 0 {
		C.memcpy(buf, unsafe.Pointer(&b[0]), C.size_t(len(b)))
	}
	var n C.int
	rc := C.libusb_bulk_transfer(d.h, ep, (*C.uchar)(buf), C.int(len(b)), &n, C.uint(max(timeout.Milliseconds(), 1)))
	if ep&C.LIBUSB_ENDPOINT_IN != 0 && n > 0 {
		C.memcpy(unsafe.Pointer(&b[0]), buf, C.size_t(n))
	}
	return int(n), check(rc)
}

// Write sends b to the out endpoint, waiting at most timeout.
func (d *Device) Write(b []byte, timeout time.Duration) (int, error) {
	return d.bulk(d.out, b, timeout)
}

// Read reads into b from the in endpoint, waiting at most timeout.
func (d *Device) Read(b []byte, timeout time.Duration) (int, error) { return d.bulk(d.in, b, timeout) }

// Close releases the interface and closes the device.
func (d *Device) Close() error {
	C.libusb_release_interface(d.h, d.iface)
	d.closeHandle()
	return nil
}

func (d *Device) closeHandle() {
	C.libusb_close(d.h)
	C.libusb_exit(d.ctx)
}
