package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	xdraw "golang.org/x/image/draw"
)

// The user's avatar in the desktop chat: a bundled icon preset from
// icons/ (the Iconify files of icons/README.md) or a picture the user
// uploads, cropped square and stored in the desktop config directory so
// the chosen original can move or disappear. Without either the chat
// header keeps the channel glyph it always had.
const (
	// avatarImageMaxBytes bounds an uploaded image as read.
	avatarImageMaxBytes = 5 << 20
	// avatarImageSide is the square picture kept on disk. It is decoded at
	// twice the display size of the largest avatar the app draws, so the
	// header and the settings preview stay crisp on Retina screens.
	avatarImageSide = 256
	// avatarSourceMaxSide rejects images whose decoded pixels would be
	// unreasonable to hold in memory just to crop an avatar.
	avatarSourceMaxSide = 2048
)

// avatarPresets are the bundled avatar icons, in the order the settings
// picker shows them. Each one is icons/lucide-<name>.svg.
var avatarPresets = []string{
	"smile", "cat", "dog", "bird", "rabbit", "fish",
	"ghost", "rocket", "star", "coffee", "leaf", "moon",
}

// avatarPresetSVG returns the bundled avatar icon for name, or nil when
// name is not one of avatarPresets.
func avatarPresetSVG(name string) *ui.SVG {
	for _, preset := range avatarPresets {
		if preset == name {
			return vendoredIcon("lucide-" + name)
		}
	}
	return nil
}

// avatarChoice is the avatar the profile selects after validation. Kind
// is "", "preset" or "image"; a missing or unknown choice falls back to
// the default channel glyph.
type avatarChoice struct {
	Kind   string
	Preset string
}

// avatarChoice resolves the avatar signals without touching the UI, so
// view code can key off it.
func (a *desktopApp) avatarChoice() avatarChoice {
	switch a.sfAvatarKind.Get() {
	case desktopclient.AvatarKindPreset:
		preset := a.sfAvatarPreset.Get()
		if avatarPresetSVG(preset) == nil {
			return avatarChoice{}
		}
		return avatarChoice{Kind: desktopclient.AvatarKindPreset, Preset: preset}
	case desktopclient.AvatarKindImage:
		a.avatarRev.Get()
		if _, err := os.Stat(desktopclient.AvatarImagePath()); err != nil {
			return avatarChoice{}
		}
		return avatarChoice{Kind: desktopclient.AvatarKindImage}
	default:
		return avatarChoice{}
	}
}

// avatarRenderKey names what the avatar currently draws, so a reactive
// list rebuilds its mark only when the choice or the picture changes.
func (a *desktopApp) avatarRenderKey() string {
	choice := a.avatarChoice()
	switch choice.Kind {
	case desktopclient.AvatarKindImage:
		return "image:" + strconv.Itoa(a.avatarRev.Get())
	case desktopclient.AvatarKindPreset:
		return "preset:" + choice.Preset
	default:
		return "default"
	}
}

// customIdentityActive reports whether the user has set a name or a
// usable avatar, in which case the turn header names the user instead of
// the channel.
func (a *desktopApp) customIdentityActive() bool {
	if desktopclient.NormalizeDisplayName(a.sfDisplayName.Get()) != "" {
		return true
	}
	return a.avatarChoice().Kind != ""
}

// userAvatarView draws the user's avatar in a fixed size box: the
// uploaded picture, a bundled preset on a tinted disc, or the monitor
// glyph when only the display name is customized.
func (a *desktopApp) userAvatarView(size float32) ui.Element {
	el := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center))
	el.Children(func() {
		ui.For(func() []string { return []string{a.avatarRenderKey()} },
			func(key string) string { return key }, func(key string) {
				kind, name, _ := strings.Cut(key, ":")
				switch kind {
				case "image":
					if bitmap := avatarImageBitmap(size); bitmap != nil {
						ui.Image(bitmap).Label("Your avatar").AccessHidden(true).Style(
							s.Width(size), s.Height(size), s.Radius(size/2), s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								if ui.Current().Theme().Dark {
									return s.Of(s.BorderWidth(1), s.BorderColor(tokens.PanelBorder))
								}
								return s.Of(s.BorderWidth(0))
							}))
						return
					}
				case "preset":
					if svg := avatarPresetSVG(name); svg != nil {
						el := ui.Box().Style(s.Width(size), s.Height(size), s.Radius(size/2), s.NoShrink(true),
							s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
							s.Background(accentSoft), s.BorderWidth(1), s.BorderColor(tokens.Border)).
							Label("Your avatar").AccessHidden(true)
						el.Children(func() {
							ui.Icon(svg).Style(s.Width(size*0.62), s.Height(size*0.62), s.TextColor(tokens.Text))
						})
						return
					}
				}
				iconGlyph(icons.monitor, size*0.78)
			})
	})
	return el
}

// avatarCacheKey names one decoded avatar bitmap: the file it came from
// and the pixel side it was decoded at.
type avatarCacheKey struct {
	path string
	side int
}

var (
	avatarMarksMu sync.Mutex
	avatarMarks   = map[avatarCacheKey]*ui.Bitmap{}
)

// avatarImageBitmap returns the uploaded avatar decoded at twice the
// display size for Retina screens, cached per file and size. It is nil
// when no picture is stored or it cannot be decoded.
func avatarImageBitmap(displaySize float32) *ui.Bitmap {
	side := int(displaySize * 2)
	if side <= 0 {
		return nil
	}
	path := desktopclient.AvatarImagePath()
	key := avatarCacheKey{path: path, side: side}
	avatarMarksMu.Lock()
	if bitmap, ok := avatarMarks[key]; ok {
		avatarMarksMu.Unlock()
		return bitmap
	}
	avatarMarksMu.Unlock()
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	bitmap, err := ui.DecodeBitmapScaled(raw, side)
	if err != nil {
		return nil
	}
	avatarMarksMu.Lock()
	avatarMarks[key] = bitmap
	avatarMarksMu.Unlock()
	return bitmap
}

// resetAvatarImageCache forgets decoded avatars after the stored picture
// changes or is removed.
func resetAvatarImageCache() {
	avatarMarksMu.Lock()
	avatarMarks = map[avatarCacheKey]*ui.Bitmap{}
	avatarMarksMu.Unlock()
}

// processAvatarImage turns a user's picture into the square PNG stored as
// the avatar: it rejects anything that is not a small enough PNG or JPEG,
// crops the center square and scales it to avatarImageSide.
func processAvatarImage(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, errors.New("image is empty")
	}
	if len(raw) > avatarImageMaxBytes {
		return nil, fmt.Errorf("image is larger than %d MB", avatarImageMaxBytes>>20)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg") {
		return nil, errors.New("use a PNG or JPEG image")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, errors.New("invalid image size")
	}
	if cfg.Width > avatarSourceMaxSide || cfg.Height > avatarSourceMaxSide {
		return nil, fmt.Errorf("image is larger than %d×%d pixels", avatarSourceMaxSide, avatarSourceMaxSide)
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("cannot decode image")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, squareAvatar(decoded, avatarImageSide)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// squareAvatar center-crops src to a square and scales it to side×side.
func squareAvatar(src image.Image, side int) *image.NRGBA {
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	short := min(w, h)
	crop := image.NewRGBA(image.Rect(0, 0, short, short))
	draw.Draw(crop, crop.Bounds(), src,
		image.Pt(bounds.Min.X+(w-short)/2, bounds.Min.Y+(h-short)/2), draw.Src)
	out := image.NewNRGBA(image.Rect(0, 0, side, side))
	if short == side {
		draw.Draw(out, out.Bounds(), crop, image.Point{}, draw.Src)
		return out
	}
	xdraw.CatmullRom.Scale(out, out.Bounds(), crop, crop.Bounds(), xdraw.Src, nil)
	return out
}

// writeAvatarImage atomically stores the processed avatar picture with
// owner-only permissions.
func writeAvatarImage(pngData []byte) error {
	path := desktopclient.AvatarImagePath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".avatar-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(pngData); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// removeAvatarImage deletes the stored uploaded picture, if any.
func removeAvatarImage() error {
	if err := os.Remove(desktopclient.AvatarImagePath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// processAvatarFile reads and processes a picture chosen from disk.
func processAvatarFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if info.Size() > avatarImageMaxBytes {
		return nil, fmt.Errorf("image is larger than %d MB", avatarImageMaxBytes>>20)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return processAvatarImage(raw)
}

// importAvatarFile processes a chosen picture and makes it the avatar.
func (a *desktopApp) importAvatarFile(path string) error {
	processed, err := processAvatarFile(path)
	if err != nil {
		return err
	}
	return a.applyAvatarImage(processed)
}

// applyAvatarImage stores a processed picture and makes it the avatar.
func (a *desktopApp) applyAvatarImage(processed []byte) error {
	if err := writeAvatarImage(processed); err != nil {
		return err
	}
	resetAvatarImageCache()
	profile := a.profile
	profile.AvatarKind = desktopclient.AvatarKindImage
	profile.AvatarPreset = ""
	if err := desktopclient.SaveProfile(profile); err != nil {
		return err
	}
	a.profile = profile
	a.sfAvatarKind.Set(desktopclient.AvatarKindImage)
	a.sfAvatarPreset.Set("")
	a.bumpAvatarRevision()
	a.setSettingsStatus("Avatar updated")
	return nil
}

// applyAvatarPreset makes a bundled icon the avatar and drops any uploaded
// picture.
func (a *desktopApp) applyAvatarPreset(name string) {
	if avatarPresetSVG(name) == nil {
		a.setSettingsStatus("Unknown avatar")
		return
	}
	if err := removeAvatarImage(); err != nil {
		a.setSettingsStatus("Avatar save failed: " + err.Error())
		return
	}
	resetAvatarImageCache()
	profile := a.profile
	profile.AvatarKind = desktopclient.AvatarKindPreset
	profile.AvatarPreset = name
	if err := desktopclient.SaveProfile(profile); err != nil {
		a.setSettingsStatus("Avatar save failed: " + err.Error())
		return
	}
	a.profile = profile
	a.sfAvatarKind.Set(desktopclient.AvatarKindPreset)
	a.sfAvatarPreset.Set(name)
	a.bumpAvatarRevision()
	a.setSettingsStatus("Avatar updated")
}

// applyDefaultAvatar returns to the channel glyph and drops any uploaded
// picture.
func (a *desktopApp) applyDefaultAvatar() {
	if err := removeAvatarImage(); err != nil {
		a.setSettingsStatus("Avatar reset failed: " + err.Error())
		return
	}
	resetAvatarImageCache()
	profile := a.profile
	profile.AvatarKind = ""
	profile.AvatarPreset = ""
	if err := desktopclient.SaveProfile(profile); err != nil {
		a.setSettingsStatus("Avatar reset failed: " + err.Error())
		return
	}
	a.profile = profile
	a.sfAvatarKind.Set("")
	a.sfAvatarPreset.Set("")
	a.bumpAvatarRevision()
	a.setSettingsStatus("Avatar reset to default")
}

// bumpAvatarRevision makes views that show the uploaded picture rebuild.
func (a *desktopApp) bumpAvatarRevision() {
	a.avatarRev.Set(a.avatarRev.Peek() + 1)
}

// uploadAvatarImage opens the native file picker and imports the chosen
// picture as the avatar. It runs the blocking dialog off the UI loop and
// lands the result back on it.
func (a *desktopApp) uploadAvatarImage() {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:  a.settingsWin,
			Title:   "Choose an avatar image",
			Filters: []mygo.FileFilter{{Name: "Images", Extensions: []string{"png", "jpg", "jpeg"}}},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		processed, err := processAvatarFile(paths[0])
		if err != nil {
			a.postMain(func() { a.setSettingsStatus("Avatar update failed: " + err.Error()) })
			return
		}
		a.postMain(func() {
			if err := a.applyAvatarImage(processed); err != nil {
				a.setSettingsStatus("Avatar update failed: " + err.Error())
			}
		})
	}()
}

// identityAvatarView is the wide Identity settings row: a live preview of
// the avatar, the preset picker and the upload and reset actions.
func (a *desktopApp) identityAvatarView() {
	ui.Text("Avatar").Style(settingRowTitleStyle)
	ui.Text("Shown on your messages in the desktop chat. Saved on this computer.").Style(formHelpStyle)
	ui.Row().Style(settingsListRow, s.Gap(12)).Children(func() {
		a.userAvatarView(40)
		ui.Column().Style(s.Gap(2), s.MinWidth(0)).Children(func() {
			ui.Text(func() string {
				if name := desktopclient.NormalizeDisplayName(a.sfDisplayName.Get()); name != "" {
					return name
				}
				return "Default"
			}).Style(rem(13), s.FontWeight(s.Medium))
			ui.Text(func() string {
				switch a.avatarChoice().Kind {
				case desktopclient.AvatarKindPreset:
					return "Bundled icon"
				case desktopclient.AvatarKindImage:
					return "Uploaded image"
				default:
					return "Channel icon"
				}
			}).Style(formHelpStyle)
		})
	})
	ui.Row().Style(settingsActionRow).Children(func() {
		for _, name := range avatarPresets {
			name := name
			selected := func() bool {
				choice := a.avatarChoice()
				return choice.Kind == desktopclient.AvatarKindPreset && choice.Preset == name
			}
			btn := ui.ButtonBase().Label("Avatar "+name).Tooltip(name).
				OnClick(func() { a.applyAvatarPreset(name) }).
				Style(s.Width(34), s.Height(34), s.Padding(0), s.Radius(999),
					s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
					s.Dynamic(func() s.Attr {
						if selected() {
							return s.Of(s.BorderWidth(1), s.BorderColor(tokens.Accent), s.Background(accentSoft))
						}
						return s.Of(s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(s.Transparent))
					}),
					s.Hover(s.Background(tokens.SurfaceHover)))
			btn.Children(func() {
				ui.Icon(avatarPresetSVG(name)).Style(s.Width(18), s.Height(18), s.TextColor(tokens.Text))
			})
		}
	})
	ui.Row().Style(settingsActionRow).Children(func() {
		ui.Button("Upload image…").OnClick(a.uploadAvatarImage)
		ui.Button("Reset to default").OnClick(a.applyDefaultAvatar).
			Disabled(func() bool { return a.avatarChoice().Kind == "" })
	})
	formHelp("PNG or JPEG up to 5 MB; the picture is cropped square and kept in the desktop config directory.")
}
