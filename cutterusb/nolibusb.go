//go:build !usb

package cutterusb

// Available reports whether this build can talk to a cutter over USB. It
// needs libusb, through cgo and the "usb" build tag.
const Available = false

// Open always fails in a build without libusb.
func Open() (Device, error) { return nil, ErrNoCutter }
