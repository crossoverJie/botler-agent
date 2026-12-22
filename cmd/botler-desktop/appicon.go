package main

import (
	_ "embed"
	"runtime"

	"github.com/egoist/mygo"
)

// The app icon is embedded so that the plain `go build` binary shows it
// without a bundle: mygo applies it to the Dock (macOS), to the taskbar and
// title bar of every window (Windows) and to the windows (Linux).
//
//go:embed assets/botler-agent-icon-512.png
var appIcon512 []byte

//go:embed assets/botler-agent-icon-256.png
var appIcon256 []byte

// appIconPNG returns the embedded icon for the current platform: Windows
// icons top out at 256 pixels, every other platform takes the larger one.
func appIconPNG() []byte {
	if runtime.GOOS == "windows" {
		return appIcon256
	}
	return appIcon512
}

// applyAppIcon gives the running app the icon at run time.
func applyAppIcon() error {
	if !useEmbeddedAppIcon(mygo.App.IsPackaged()) {
		return nil
	}
	return mygo.App.Dock.SetIcon(appIconPNG())
}

// useEmbeddedAppIcon reports whether an app needs the embedded PNG at run
// time. A packaged app already carries its icon on macOS (the .icns of the
// bundle) and on Windows (the icon resource of the executable), which the
// system draws per size, so only the plain binary has none. Linux windows
// take their icon at run time even when packaged: there the .desktop entry
// gives the launcher its icon, not the window.
func useEmbeddedAppIcon(packaged bool) bool {
	return !packaged || runtime.GOOS == "linux"
}
