package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAppIconPNG(t *testing.T) {
	want := 512
	if runtime.GOOS == "windows" {
		want = 256
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(appIconPNG()))
	if err != nil {
		t.Fatalf("decode app icon: %v", err)
	}
	if cfg.Width != want || cfg.Height != want {
		t.Fatalf("app icon is %dx%d, want %dx%d", cfg.Width, cfg.Height, want, want)
	}
}

// TestMacAppIconUsesIconGridMargins guards the macOS rendition against a
// full-bleed drop: Dock and Cmd-Tab draw it beside icons that keep the
// standard 1024-point grid, so it must carry the same transparent margin.
func TestMacAppIconUsesIconGridMargins(t *testing.T) {
	img, err := png.Decode(bytes.NewReader(appIconMac512))
	if err != nil {
		t.Fatalf("decode macOS icon: %v", err)
	}
	b := img.Bounds()
	minX, minY, maxX, maxY := b.Max.X, b.Max.Y, -1, -1
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a > 0x7fff {
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	size := b.Dx()
	inset := size / 10
	if minX < inset-2 || minY < inset-2 || maxX > size-inset+1 || maxY > size-inset+1 {
		t.Fatalf("macOS icon artwork = (%d,%d)-(%d,%d) in %dpx, want about %dpx transparent margin",
			minX, minY, maxX, maxY, size, inset)
	}
	if _, _, _, a := img.At(b.Min.X, b.Min.Y).RGBA(); a != 0 {
		t.Error("macOS icon corner should be transparent")
	}
}

func TestUseEmbeddedAppIcon(t *testing.T) {
	if !useEmbeddedAppIcon(false) {
		t.Error("a plain binary has no icon of its own and needs the embedded one")
	}
	if got, want := useEmbeddedAppIcon(true), runtime.GOOS == "linux"; got != want {
		t.Errorf("packaged app on %s: use embedded icon = %v, want %v", runtime.GOOS, got, want)
	}
}

// TestAssetIconsAreSquarePNGs guards every shipped icon (the loose sizes and
// the macOS iconset) against a bad drop into assets/.
func TestAssetIconsAreSquarePNGs(t *testing.T) {
	var checked int
	err := filepath.WalkDir("assets", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.EqualFold(filepath.Ext(path), ".png") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Errorf("%s is not a PNG: %v", path, err)
			return nil
		}
		if cfg.Width != cfg.Height {
			t.Errorf("%s is %dx%d, want a square", path, cfg.Width, cfg.Height)
		}
		checked++
		return nil
	})
	if err != nil {
		t.Fatalf("walk assets: %v", err)
	}
	if checked == 0 {
		t.Fatal("no PNG icons found under assets")
	}
}

// TestMygoConfigNamesTheAppIcon checks the files `mygo build` takes the icon
// of the packaged app from, which mygo.json at the repository root names.
func TestMygoConfigNamesTheAppIcon(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "mygo.json"))
	if err != nil {
		t.Fatalf("read mygo.json: %v", err)
	}
	var config struct {
		Name       string `json:"name"`
		Identifier string `json:"identifier"`
		Icon       string `json:"icon"`
		Windows    struct {
			Icon string `json:"icon"`
		} `json:"windows"`
		MacOS struct {
			Icon string `json:"icon"`
		} `json:"macos"`
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatalf("parse mygo.json: %v", err)
	}
	if config.Name == "" || config.Identifier == "" {
		t.Errorf("mygo.json needs a name and an identifier, got %q and %q", config.Name, config.Identifier)
	}
	root := filepath.Join("..", "..")

	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(config.Icon)))
	if err != nil {
		t.Fatalf("read icon %q: %v", config.Icon, err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("icon %q is not a PNG: %v", config.Icon, err)
	}
	if cfg.Width != cfg.Height || cfg.Width < 512 {
		t.Errorf("icon %q is %dx%d, want a square of at least 512x512", config.Icon, cfg.Width, cfg.Height)
	}

	ico, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(config.Windows.Icon)))
	if err != nil {
		t.Fatalf("read windows icon %q: %v", config.Windows.Icon, err)
	}
	if !strings.EqualFold(filepath.Ext(config.Windows.Icon), ".ico") {
		t.Errorf("windows icon %q is not an .ico file", config.Windows.Icon)
	}
	// An ICO directory: reserved 0, type 1 (icon), then the entry count.
	if len(ico) < 6 || binary.LittleEndian.Uint16(ico[0:]) != 0 || binary.LittleEndian.Uint16(ico[2:]) != 1 ||
		binary.LittleEndian.Uint16(ico[4:]) == 0 {
		t.Fatalf("windows icon %q is not an ICO file", config.Windows.Icon)
	}
	if entries := int(binary.LittleEndian.Uint16(ico[4:])); 6+16*entries > len(ico) {
		t.Errorf("windows icon %q declares %d entries, more than its %d bytes hold", config.Windows.Icon, entries, len(ico))
	}

	if config.MacOS.Icon != "" {
		macICNS, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(config.MacOS.Icon)))
		if err != nil {
			t.Fatalf("read macOS icon %q: %v", config.MacOS.Icon, err)
		}
		if !bytes.HasPrefix(macICNS, []byte("icns")) {
			t.Fatalf("macOS icon %q is not an .icns file", config.MacOS.Icon)
		}
	} else {
		t.Error("mygo.json should point macOS at the icon-grid .icns")
	}
}
