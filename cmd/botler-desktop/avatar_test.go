package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/ui"
)

func TestAvatarPresetsAndChannelIconsAreVendored(t *testing.T) {
	if len(avatarPresets) == 0 {
		t.Fatal("no avatar presets")
	}
	seen := map[string]bool{}
	for _, name := range avatarPresets {
		if seen[name] {
			t.Errorf("duplicate avatar preset %q", name)
		}
		seen[name] = true
		if avatarPresetSVG(name) == nil {
			t.Errorf("avatar preset %q has no embedded SVG", name)
		}
	}
	if avatarPresetSVG("not-a-preset") != nil {
		t.Error("unknown preset should have no SVG")
	}
	for _, name := range []string{"si-telegram", "si-wechat"} {
		if vendoredIcon(name) == nil {
			t.Errorf("channel icon %q is not embedded", name)
		}
	}
}

// avatarTestPNG makes a w×h PNG split vertically: the left half red, the right
// half blue.
func avatarTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{R: 220, G: 40, B: 40, A: 255}
			if x >= w/2 {
				c = color.RGBA{R: 40, G: 60, B: 220, A: 255}
			}
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestProcessAvatarImageCropsCenterSquareAndScales(t *testing.T) {
	processed, err := processAvatarImage(avatarTestPNG(t, 400, 200))
	if err != nil {
		t.Fatalf("processAvatarImage: %v", err)
	}
	decoded, err := png.Decode(bytes.NewReader(processed))
	if err != nil {
		t.Fatal(err)
	}
	if b := decoded.Bounds(); b.Dx() != avatarImageSide || b.Dy() != avatarImageSide {
		t.Fatalf("processed avatar = %dx%d, want %dx%d", b.Dx(), b.Dy(), avatarImageSide, avatarImageSide)
	}
	left := decoded.At(avatarImageSide/4, avatarImageSide/2)
	right := decoded.At(avatarImageSide*3/4, avatarImageSide/2)
	if r, _, b, _ := left.RGBA(); r>>8 < 150 || b>>8 > 100 {
		t.Errorf("left quarter of the cropped square = %v, want red", color.RGBAModel.Convert(left))
	}
	if r, _, b, _ := right.RGBA(); b>>8 < 150 || r>>8 > 100 {
		t.Errorf("right quarter of the cropped square = %v, want blue", color.RGBAModel.Convert(right))
	}
}

func TestProcessAvatarImageRejectsInvalidInput(t *testing.T) {
	wide, err := func() ([]byte, error) {
		img := image.NewRGBA(image.Rect(0, 0, avatarSourceMaxSide+1, 1))
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"not an image", []byte("hello")},
		{"too many bytes", bytes.Repeat([]byte{0x89}, avatarImageMaxBytes+1)},
		{"too wide", wide},
	}
	for _, tc := range cases {
		if _, err := processAvatarImage(tc.data); err == nil {
			t.Errorf("%s: processAvatarImage accepted invalid input", tc.name)
		}
	}
}

func TestAvatarImageIsStoredAndCachedPerSize(t *testing.T) {
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	resetAvatarImageCache()
	processed, err := processAvatarImage(avatarTestPNG(t, 64, 64))
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAvatarImage(processed); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(desktopclient.AvatarImagePath())
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("stored avatar mode = %o, want 600", perm)
	}
	first := avatarImageBitmap(18)
	if first == nil {
		t.Fatal("avatarImageBitmap(18) = nil")
	}
	if w, h := ui.ImageSize(first); w != 36 || h != 36 {
		t.Errorf("avatar bitmap = %vx%v, want 36x36", w, h)
	}
	if again := avatarImageBitmap(18); again != first {
		t.Error("avatarImageBitmap decoded again instead of reusing the cached bitmap")
	}
	resetAvatarImageCache()
	if fresh := avatarImageBitmap(18); fresh == first {
		t.Error("resetAvatarImageCache did not drop the cached bitmap")
	}
	if err := removeAvatarImage(); err != nil {
		t.Fatal(err)
	}
	resetAvatarImageCache()
	if bitmap := avatarImageBitmap(18); bitmap != nil {
		t.Error("avatarImageBitmap returned a bitmap after the picture was removed")
	}
}

func TestImportAvatarFilePersistsAndResets(t *testing.T) {
	app := testSettingsApp(t)
	source := filepath.Join(t.TempDir(), "me.png")
	if err := os.WriteFile(source, avatarTestPNG(t, 80, 60), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.importAvatarFile(source); err != nil {
		t.Fatalf("importAvatarFile: %v", err)
	}
	if app.avatarChoice().Kind != desktopclient.AvatarKindImage {
		t.Fatalf("avatar choice = %+v, want image", app.avatarChoice())
	}
	if _, err := os.Stat(desktopclient.AvatarImagePath()); err != nil {
		t.Fatalf("stored avatar missing: %v", err)
	}
	saved, err := desktopclient.LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if saved.AvatarKind != desktopclient.AvatarKindImage || saved.AvatarPreset != "" {
		t.Fatalf("saved avatar = %q/%q, want image with no preset", saved.AvatarKind, saved.AvatarPreset)
	}
	if app.avatarRenderKey() == "default" || !strings.HasPrefix(app.avatarRenderKey(), "image:") {
		t.Errorf("avatarRenderKey = %q, want an image key", app.avatarRenderKey())
	}

	app.applyAvatarPreset("cat")
	if app.avatarChoice().Kind != desktopclient.AvatarKindPreset || app.avatarChoice().Preset != "cat" {
		t.Fatalf("avatar choice after preset = %+v, want preset cat", app.avatarChoice())
	}
	if _, err := os.Stat(desktopclient.AvatarImagePath()); !os.IsNotExist(err) {
		t.Errorf("switching to a preset left the uploaded picture behind: %v", err)
	}

	app.applyDefaultAvatar()
	if app.avatarChoice().Kind != "" {
		t.Errorf("avatar choice after reset = %+v, want default", app.avatarChoice())
	}
	saved, err = desktopclient.LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if saved.AvatarKind != "" || saved.AvatarPreset != "" {
		t.Fatalf("saved avatar after reset = %q/%q, want empty", saved.AvatarKind, saved.AvatarPreset)
	}
}

func TestImportAvatarFileRejectsInvalidPictures(t *testing.T) {
	app := testSettingsApp(t)
	source := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(source, []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.importAvatarFile(source); err == nil {
		t.Fatal("importAvatarFile accepted a non-image")
	}
	if app.profile.AvatarKind != "" {
		t.Errorf("failed import changed avatar kind to %q", app.profile.AvatarKind)
	}
}

func TestUnknownOrMissingAvatarFallsBackToDefault(t *testing.T) {
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	profile.AvatarKind = desktopclient.AvatarKindPreset
	profile.AvatarPreset = "not-a-preset"
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	if choice := app.avatarChoice(); choice.Kind != "" {
		t.Errorf("unknown preset resolved to %+v, want default", choice)
	}

	profile.AvatarKind = desktopclient.AvatarKindImage
	profile.AvatarPreset = ""
	app = newDesktopApp(profile)
	t.Cleanup(app.cancel)
	if choice := app.avatarChoice(); choice.Kind != "" {
		t.Errorf("missing picture resolved to %+v, want default", choice)
	}
}

func TestTurnHeaderShowsCustomUserIdentity(t *testing.T) {
	app := seededTimelineApp(t, 0, twoTurns())
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if !tester.HasText("Desktop") {
		t.Fatalf("default turn header missing Desktop: %v", tester.Texts())
	}
	app.profile.DisplayName = "Alice"
	app.sfDisplayName.Set("Alice")
	app.sfAvatarKind.Set(desktopclient.AvatarKindPreset)
	app.sfAvatarPreset.Set("cat")
	tester.Frame()
	tester.Frame()

	texts := tester.Texts()
	if got := countTexts(texts, "Alice"); got != 2 {
		t.Errorf("display name shows %d times, want once per user turn (2): %v", got, texts)
	}
	if got := countTexts(texts, "Desktop"); got != 0 {
		t.Errorf("Desktop still shows %d times after customizing identity: %v", got, texts)
	}
	if got := countTexts(texts, "Telegram"); got != 1 {
		t.Errorf("Telegram channel shows %d times, want once as the suffix of the Telegram turn: %v", got, texts)
	}
	avatar := mustFind(t, tester, "Your avatar")
	if diff := avatar.W - 18; diff < -0.75 || diff > 0.75 {
		t.Errorf("user avatar width = %.1f, want 18", avatar.W)
	}
	if diff := avatar.H - 18; diff < -0.75 || diff > 0.75 {
		t.Errorf("user avatar height = %.1f, want 18", avatar.H)
	}
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Errorf("custom identity left untracked reads: %v", untracked)
	}
}

func TestTurnHeaderDefaultKeepsChannelName(t *testing.T) {
	app := seededTimelineApp(t, 0, twoTurns())
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()
	if got := countTexts(tester.Texts(), "Desktop"); got != 1 {
		t.Errorf("Desktop shows %d times, want once in the default turn header", got)
	}
	if _, ok := tester.Find("Your avatar"); ok {
		t.Error("default turn header should not draw a user avatar")
	}
}

func TestIdentitySettingsEditNameAndAvatar(t *testing.T) {
	app := testSettingsApp(t)
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	app.settingsCategory.Set("identity")
	tester.Frame()
	for _, want := range []string{"Identity", "Display name", "Avatar", "Upload image…", "Reset to default"} {
		if !tester.HasText(want) {
			t.Fatalf("identity page missing %q: %v", want, tester.Texts())
		}
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "Avatar cat"); !ok {
		t.Fatalf("identity page missing preset buttons: %v", tester.AccessAll())
	}
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Errorf("identity page has untracked reads: %v", untracked)
	}

	app.sfDisplayName.Set("Alice")
	tester.Frame()
	if app.profile.DisplayName != "Alice" {
		t.Fatalf("profile display name = %q, want Alice", app.profile.DisplayName)
	}
	saved, err := desktopclient.LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if saved.DisplayName != "Alice" {
		t.Fatalf("saved display name = %q, want Alice", saved.DisplayName)
	}

	if err := tester.Click("Avatar cat"); err != nil {
		t.Fatalf("clicking avatar preset: %v", err)
	}
	tester.Frame()
	if app.profile.AvatarKind != desktopclient.AvatarKindPreset || app.profile.AvatarPreset != "cat" {
		t.Fatalf("profile avatar = %q/%q, want preset cat", app.profile.AvatarKind, app.profile.AvatarPreset)
	}
	saved, err = desktopclient.LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if saved.AvatarKind != desktopclient.AvatarKindPreset || saved.AvatarPreset != "cat" {
		t.Fatalf("saved avatar = %q/%q, want preset cat", saved.AvatarKind, saved.AvatarPreset)
	}

	if err := tester.Click("Reset to default"); err != nil {
		t.Fatalf("clicking reset: %v", err)
	}
	tester.Frame()
	if app.profile.AvatarKind != "" || app.profile.AvatarPreset != "" {
		t.Fatalf("profile avatar after reset = %q/%q, want default", app.profile.AvatarKind, app.profile.AvatarPreset)
	}
}
