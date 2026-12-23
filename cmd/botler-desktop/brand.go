package main

import (
	_ "embed"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The Botler logo marks the app inside its own window: the title bar, the
// empty chat and the identity row of every reply. The 128 pixel full-bleed
// icon is the source for all of them (its rounded corners are baked into
// the PNG, so the macOS icon-grid variant with its padding is not used
// here). Each display size is decoded once at twice that size in pixels to
// stay crisp on Retina screens, so the 1024 master never has to enter the
// binary for this.
//
//go:embed assets/botler-agent-icon-128.png
var brandLogoPNG []byte

var (
	brandMarksMu sync.Mutex
	brandMarks   = map[int]*ui.Bitmap{}
)

// brandBitmap returns the logo's bitmap for a mark shown at displaySize
// DIPs, decoded at twice that size for Retina screens. Each size decodes
// once and is shared by every mark that shows it.
func brandBitmap(displaySize float32) *ui.Bitmap {
	side := int(displaySize * 2)
	if side <= 0 {
		return nil
	}
	brandMarksMu.Lock()
	defer brandMarksMu.Unlock()
	if bitmap, ok := brandMarks[side]; ok {
		return bitmap
	}
	bitmap, err := ui.DecodeBitmapScaled(brandLogoPNG, side)
	if err != nil {
		bitmap = nil
	}
	brandMarks[side] = bitmap
	return bitmap
}

// brandMarkStyle sizes and rounds a logo mark. In dark mode the logo's
// near-black tile would melt into the window, so the mark takes a hairline
// outline; in light mode the baked rounded corners are enough.
func brandMarkStyle(displaySize, radius float32) []s.Attr {
	return []s.Attr{
		s.Width(displaySize), s.Height(displaySize), s.Radius(radius), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			if ui.Current().Theme().Dark {
				return s.Of(s.BorderWidth(1), s.BorderColor(tokens.PanelBorder))
			}
			return s.Of(s.BorderWidth(0))
		}),
	}
}

// brandMark shows the Botler logo at displaySize DIPs with corners rounded
// by radius. The caller names it, or hides it from assistive technology
// when it only repeats an identity already told.
func brandMark(bitmap *ui.Bitmap, displaySize, radius float32) ui.Element {
	return ui.Image(bitmap).Style(brandMarkStyle(displaySize, radius)...)
}
