package main

import (
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// surface fills a floating dialog, popover, banner or toast with MyGo's
// Liquid Glass material, tinted gently so the warm paper palette stays
// recognizable and legible. Under OS Reduce Transparency MyGo falls back to
// an opaque surface automatically. Plain cards and lists stay flat and rely
// on borders and spacing instead.
func surface(e ui.Element, tint s.Color) ui.Element {
	return e.Material(glass.Glass{
		Style: glass.Regular,
		Tint:  tint.Alpha(0.56),
	})
}

// trackSurface fills a title bar track or chip with a lighter translucent
// glass, as Mojian draws its context chips.
func trackSurface(e ui.Element, tint s.Color) ui.Element {
	return e.Material(glass.Glass{
		Style: glass.Regular,
		Tint:  tint.Alpha(0.42),
	})
}
