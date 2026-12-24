package main

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestShellCardRadiusTracksWindowCorners(t *testing.T) {
	for _, tc := range []struct {
		name         string
		windowCorner float64
		want         float32
	}{
		{"macOS 26 hidden inset title bar", 26, 18},
		{"rounded window", 22, 14},
		{"concentric radius at the base", 18, 10},
		{"older macOS", 16, 10},
		{"macOS before 26", 10, 10},
		{"Windows 11", 8, 10},
		{"full screen or Linux", 0, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := shellCardRadius(tc.windowCorner); got != tc.want {
				t.Fatalf("shellCardRadius(%v) = %v, want %v", tc.windowCorner, got, tc.want)
			}
		})
	}
}

func pixelClose(a, b color.RGBA) bool {
	const tolerance = 2
	diff := func(x, y uint8) bool {
		if x > y {
			x, y = y, x
		}
		return y-x <= tolerance
	}
	return diff(a.R, b.R) && diff(a.G, b.G) && diff(a.B, b.B)
}

// TestShellCardsFollowWindowCornerRadius pins that the shell cards use the
// radius synced from the window's corners: at radius 18 the card's corner
// opens up to the backdrop where radius 10 still fills it.
func TestShellCardsFollowWindowCornerRadius(t *testing.T) {
	app := seededChatApp(t, 4)
	const width, height = 1180, 780
	tester := ui.NewTester(app.view, width, height)
	tester.Frame()

	// Sidebar card bottom-left corner (card edge layoutGap in from the window).
	sidebarAtTen := tester.Image().RGBAAt(layoutGap+4, height-layoutGap-4)
	// Content card bottom-right corner.
	contentAtTen := tester.Image().RGBAAt(width-layoutGap-4, height-layoutGap-4)

	app.mainShellRadius.Set(18)
	tester.Frame()

	if got := tester.Image().RGBAAt(layoutGap+4, height-layoutGap-4); pixelClose(got, sidebarAtTen) {
		t.Errorf("sidebar corner stayed %v at radius 18, want the backdrop inside the wider arc", got)
	}
	if got := tester.Image().RGBAAt(width-layoutGap-4, height-layoutGap-4); pixelClose(got, contentAtTen) {
		t.Errorf("content card corner stayed %v at radius 18, want the backdrop inside the wider arc", got)
	}
}

// TestSettingsRailFollowsWindowCornerRadius pins that the settings rail card
// uses its own synced radius, inset layoutGap from the window's bottom edge.
func TestSettingsRailFollowsWindowCornerRadius(t *testing.T) {
	app := testSettingsApp(t)
	const width, height = 820, 660
	tester := ui.NewTester(app.settingsView, width, height)
	tester.Frame()

	cornerAtTen := tester.Image().RGBAAt(layoutGap+4, height-layoutGap-4)
	app.settingsShellRadius.Set(18)
	tester.Frame()

	cornerAtEighteen := tester.Image().RGBAAt(layoutGap+4, height-layoutGap-4)
	if pixelClose(cornerAtTen, cornerAtEighteen) {
		t.Fatalf("settings rail corner stayed %v at radius 18, want the backdrop inside the wider arc", cornerAtEighteen)
	}
}
