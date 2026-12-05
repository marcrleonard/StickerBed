//go:build !unix

package desktop

import "errors"

// Lock isn't built for this system yet: the desktop app runs on macOS and
// Linux.
func Lock(path string) (release func(), err error) {
	return nil, errors.New("the desktop app runs on macOS and Linux only for now")
}
