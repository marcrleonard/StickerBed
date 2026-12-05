//go:build !wails

package main

import "errors"

// appBuilt reports whether this build has the app window (build tag
// "wails").
const appBuilt = false

// runApp needs the Wails build; see README, "Running from source".
func runApp(args []string) error {
	return errors.New("this build has no app window; build with -tags wails (make mac-app), or run `stickerbed desktop` to use the browser")
}
