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
// macOS alone gets the variant laid out on its icon grid (an 820-point tile
// centered in a 1024-point canvas); the other platforms keep the full-bleed
// square artwork.
//
//go:embed assets/macos/botler-agent-icon-512.png
var appIconMac512 []byte

//go:embed assets/botler-agent-icon-512.png
var appIcon512 []byte

//go:embed assets/botler-agent-icon-256.png
var appIcon256 []byte

// appIconPNG returns the embedded icon for the current platform: Windows
// icons top out at 256 pixels, macOS takes the icon-grid rendition so Dock
// and Cmd-Tab show the same silhouette and margin as other Mac apps, and
// Linux takes the full-bleed 512 pixel icon.
func appIconPNG() []byte {
	switch runtime.GOOS {
	case "windows":
		return appIcon256
	case "darwin":
		return appIconMac512
	default:
		return appIcon512
	}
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
