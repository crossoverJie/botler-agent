package main

import (
	"testing"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/ui"
)

func TestBrandBitmapDecodesEachDisplaySizeOnce(t *testing.T) {
	for _, tc := range []struct {
		display, pixels float32
	}{
		{18, 36},
		{20, 40},
		{64, 128},
	} {
		bitmap := brandBitmap(tc.display)
		if bitmap == nil {
			t.Fatalf("brandBitmap(%v) returned nil", tc.display)
		}
		w, h := ui.ImageSize(bitmap)
		if w != tc.pixels || h != tc.pixels {
			t.Errorf("brandBitmap(%v) = %vx%v, want %vx%v", tc.display, w, h, tc.pixels, tc.pixels)
		}
		if again := brandBitmap(tc.display); again != bitmap {
			t.Errorf("brandBitmap(%v) decoded again instead of reusing the cached bitmap", tc.display)
		}
	}
	if bitmap := brandBitmap(0); bitmap != nil {
		t.Errorf("brandBitmap(0) = %v, want nil", bitmap)
	}
}

func TestTopBarShowsBrandMarkOnlyOnChat(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	const width, height = 1180, 780
	tester := ui.NewTester(app.view, width, height)
	tester.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Right: 40, Bottom: 38, ControlsLeft: 12})
	tester.Frame()

	logo, ok := tester.Find("Botler logo")
	if !ok {
		t.Fatal("chat top bar has no brand mark")
	}
	if diff := logo.W - 20; diff < -0.75 || diff > 0.75 {
		t.Errorf("brand mark width = %.1f, want 20", logo.W)
	}
	if diff := logo.H - 20; diff < -0.75 || diff > 0.75 {
		t.Errorf("brand mark height = %.1f, want 20", logo.H)
	}
	// The top bar sits right of the 200 DIP sidebar, with the title bar's
	// traffic-light inset before its first control.
	wantX := float32(200 + 78 + 16)
	if logo.X < wantX-0.75 || logo.X > wantX+0.75 {
		t.Errorf("brand mark starts at x=%.1f, want the title bar's left inset at %.0f", logo.X, wantX)
	}
	if logo.Y < 0 || logo.Y+logo.H > 52 {
		t.Errorf("brand mark %+v is outside the title bar's height", logo)
	}
	withinWindow(t, "brand mark", logo, width, height)

	heading, ok := tester.AccessByRole(ui.RoleHeading, "Chat")
	if !ok {
		t.Fatal("top bar title is not a heading named Chat")
	}
	if gap := heading.Bounds.X - (logo.X + logo.W); gap < 7 || gap > 9 {
		t.Errorf("brand mark and title are %.1f DIPs apart, want 8", gap)
	}

	for _, page := range []string{"search", "data", "activity"} {
		app.nav.Set(page)
		tester.Frame()
		if _, ok := tester.Find("Botler logo"); ok {
			t.Errorf("%s page shows the brand mark", page)
		}
	}
	app.nav.Set("chat")
	tester.Frame()
	if _, ok := tester.Find("Botler logo"); !ok {
		t.Error("brand mark is gone after returning to chat")
	}
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Errorf("brand mark left untracked reads: %v", untracked)
	}
}

func TestChatEmptyStateShowsBrandLogo(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	const width, height = 1180, 780
	tester := ui.NewTester(app.view, width, height)
	tester.Frame()

	logo, ok := tester.AccessByRole(ui.RoleImage, "Botler")
	if !ok {
		t.Fatal("empty chat has no logo named Botler")
	}
	if diff := logo.Bounds.W - 64; diff < -0.75 || diff > 0.75 {
		t.Errorf("empty state logo width = %.1f, want 64", logo.Bounds.W)
	}
	if diff := logo.Bounds.H - 64; diff < -0.75 || diff > 0.75 {
		t.Errorf("empty state logo height = %.1f, want 64", logo.Bounds.H)
	}
	title := mustFind(t, tester, "No conversation history yet")
	if logo.Bounds.Y+logo.Bounds.H > title.Y+0.75 {
		t.Errorf("empty state logo %+v is not above its title %+v", logo.Bounds, title)
	}
	withinWindow(t, "empty state logo", logo.Bounds, width, height)
}

func TestRepliesShowBotlerIdentityRow(t *testing.T) {
	app := seededTimelineApp(t, 0, twoTurns())
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()

	if got := countTexts(tester.Texts(), "Botler"); got != 2 {
		t.Errorf("Botler identity shows %d times, want once per reply (2): %v", got, tester.Texts())
	}
	avatar := mustFind(t, tester, "Botler avatar")
	if diff := avatar.W - 18; diff < -0.75 || diff > 0.75 {
		t.Errorf("reply logo width = %.1f, want 18", avatar.W)
	}
	if diff := avatar.H - 18; diff < -0.75 || diff > 0.75 {
		t.Errorf("reply logo height = %.1f, want 18", avatar.H)
	}
	answer := mustFind(t, tester, "Answer one")
	if avatar.Y+avatar.H > answer.Y+0.75 {
		t.Errorf("reply logo %+v is not above the reply text %+v", avatar, answer)
	}
	if diff := avatar.X - answer.X; diff < -0.75 || diff > 0.75 {
		t.Errorf("reply logo starts %.1f DIPs from the reply text, want the same left edge", diff)
	}
	// The identity row names Botler without repeating the channel the
	// user's turn header already named.
	if got := countTexts(tester.Texts(), "Desktop"); got != 1 {
		t.Errorf("Desktop shows %d times, want only in the user's turn header", got)
	}
}

func TestAssistantTurnHeaderNamesBotlerAndContext(t *testing.T) {
	app := seededTimelineApp(t, 0, []timelineSeed{
		{id: "solo-bot", role: "assistant", source: "telegram", project: "notes", text: "Scheduled brief"},
	})
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()

	texts := tester.Texts()
	if got := countTexts(texts, "Botler"); got != 1 {
		t.Errorf("Botler identity shows %d times, want 1: %v", got, texts)
	}
	if got := countTexts(texts, "Telegram"); got != 1 {
		t.Errorf("channel shows %d times, want 1 in the reply identity: %v", got, texts)
	}
	if got := countTexts(texts, "notes"); got != 1 {
		t.Errorf("project chip shows %d times, want 1 in the reply identity: %v", got, texts)
	}
	avatar := mustFind(t, tester, "Botler avatar")
	brief := mustFind(t, tester, "Scheduled brief")
	if avatar.Y+avatar.H > brief.Y+0.75 {
		t.Errorf("reply logo %+v is not above the reply text %+v", avatar, brief)
	}
}
