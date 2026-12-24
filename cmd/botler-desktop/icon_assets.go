package main

import (
	"embed"
	"io/fs"
	"strings"

	"github.com/egoist/mygo/ui"
)

// The vendored icons of the icons/ directory: channel brand logos and the
// avatar presets, as Iconify serves them; see icons/README.md. Unlike the
// inline Lucide glyphs of icons.go these are parsed from files, once at
// startup, and shared by every element that shows them.
//
//go:embed icons/*.svg
var iconFiles embed.FS

var vendoredIcons = map[string]*ui.SVG{}

func init() {
	entries, err := fs.ReadDir(iconFiles, "icons")
	if err != nil {
		panic("desktop: reading vendored icons: " + err.Error())
	}
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".svg")
		if !ok {
			continue
		}
		data, err := iconFiles.ReadFile("icons/" + entry.Name())
		if err != nil {
			panic("desktop: reading vendored icon " + entry.Name() + ": " + err.Error())
		}
		vendoredIcons[name] = ui.MustParseSVG(data)
	}
}

// vendoredIcon returns a vendored icon by file name without the extension,
// as "si-telegram" or "lucide-cat", or nil when there is none.
func vendoredIcon(name string) *ui.SVG {
	return vendoredIcons[name]
}
