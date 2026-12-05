//go:build !usb || !cgo || !(darwin || linux)

package cutterusb

// Available reports whether this build can talk to a cutter over USB. It
// needs the "usb" build tag and cgo, on macOS or Linux.
const Available = false

// Open always fails in a build without libusb.
func Open() (Device, error) { return nil, ErrNoCutter }
