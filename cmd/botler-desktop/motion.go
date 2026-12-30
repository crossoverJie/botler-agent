package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Botler's motion grammar borrows Mojian's: critically damped springs for
// entrances and spatial moves (interruptible, zero overshoot) paired with
// faster ease-out exits so dismissing a sheet or banner never lingers.
// Colors answer hover and press changes on a crisp 100 ms curve. MyGo drops
// spatial movement while the desktop asks for reduced motion; colors and
// opacity still animate.
var (
	motionEaseOut = ui.CubicBezier(0.22, 1, 0.36, 1)

	motionPage = ui.Animate(&ui.Transition{
		Animation:    ui.Animation{Spring: ui.SpringOptions{Duration: 190 * time.Millisecond}},
		ExitDuration: 110 * time.Millisecond,
		ExitEase:     motionEaseOut,
		Pose:         true,
		Opacity:      true,
	})
	motionSheet = ui.Animate(&ui.Transition{
		Animation:    ui.Animation{Spring: ui.SpringOptions{Duration: 185 * time.Millisecond}},
		ExitDuration: 95 * time.Millisecond,
		ExitEase:     motionEaseOut,
		Pose:         true,
		Opacity:      true,
	})
	motionDialog = ui.Animate(&ui.Transition{
		Animation:    ui.Animation{Spring: ui.SpringOptions{Duration: 200 * time.Millisecond}},
		ExitDuration: 110 * time.Millisecond,
		ExitEase:     motionEaseOut,
		Pose:         true,
		Opacity:      true,
	})
	motionBanner = ui.Animate(&ui.Transition{
		Animation:    ui.Animation{Spring: ui.SpringOptions{Duration: 190 * time.Millisecond}},
		ExitDuration: 110 * time.Millisecond,
		ExitEase:     motionEaseOut,
		Pose:         true,
		Opacity:      true,
	})
	motionColors = ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: 100 * time.Millisecond, Ease: motionEaseOut},
		Colors:    true,
	})

	pageEnter   = s.Enter(s.Opacity(0), s.Translate(0, 3))
	pageExit    = s.Exit(s.Opacity(0), s.Translate(0, -2))
	sheetEnter  = s.Enter(s.Opacity(0), s.Translate(0, -8), s.Scale(0.98))
	sheetExit   = s.Exit(s.Opacity(0), s.Translate(0, -4), s.Scale(0.985))
	dialogEnter = s.Enter(s.Opacity(0), s.Translate(0, 8), s.Scale(0.965))
	dialogExit  = s.Exit(s.Opacity(0), s.Translate(0, 4), s.Scale(0.98))
	bannerEnter = s.Enter(s.Opacity(0), s.Translate(0, 12), s.Scale(0.97))
	bannerExit  = s.Exit(s.Opacity(0), s.Translate(0, 8))
)
