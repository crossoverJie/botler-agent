package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestMacIconGridUsesStandardMarginAndSilhouette(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	for y := 0; y < 1024; y++ {
		for x := 0; x < 1024; x++ {
			src.SetRGBA(x, y, color.RGBA{R: 40, G: 120, B: 200, A: 255})
		}
	}
	got := macIconGrid(src)
	// The tile is 820 points centered in 1024: 102 points of transparent
	// margin on every side.
	for _, pt := range []image.Point{{0, 0}, {50, 50}, {101, 512}, {512, 101}, {1023, 1023}} {
		if _, _, _, a := got.At(pt.X, pt.Y).RGBA(); a != 0 {
			t.Errorf("pixel %v has alpha %d, want transparent margin", pt, a)
		}
	}
	if _, _, _, a := got.At(512, 512).RGBA(); a != 0xffff {
		t.Errorf("center alpha = %d, want opaque", a)
	}
	// A point just inside the top edge is opaque, while the corner of the
	// tile box is cut away by the superellipse.
	if _, _, _, a := got.At(512, 103).RGBA(); a < 0x8000 {
		t.Errorf("top-center tile pixel alpha = %d, want opaque", a)
	}
	if _, _, _, a := got.At(104, 104).RGBA(); a > 0x2000 {
		t.Errorf("tile corner pixel alpha = %d, want cut by superellipse", a)
	}
}

func TestMaskCoverageFullInsideAndOutside(t *testing.T) {
	if got := maskCoverage(tileSize/2, tileSize/2); got != 1 {
		t.Errorf("center coverage = %v, want 1", got)
	}
	if got := maskCoverage(-1, 10); got != 0 {
		t.Errorf("outside coverage = %v, want 0", got)
	}
	partial := false
	for y := 0; y < 64 && !partial; y++ {
		for x := 0; x < 256; x++ {
			if c := maskCoverage(float64(x)+0.5, float64(y)+0.5); c > 0 && c < 1 {
				partial = true
				break
			}
		}
	}
	if !partial {
		t.Error("no partially covered pixel found along the curved corner")
	}
}

func TestPNGToICNSWritesHeaderAndEntries(t *testing.T) {
	images := map[int][]byte{}
	for _, size := range sizes {
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
			t.Fatal(err)
		}
		images[size] = buf.Bytes()
	}
	icns, err := pngToICNS(images)
	if err != nil {
		t.Fatal(err)
	}
	if string(icns[:4]) != "icns" {
		t.Fatalf("magic = %q, want icns", icns[:4])
	}
	if _, err := pngToICNS(map[int][]byte{}); err == nil {
		t.Fatal("missing renditions must fail")
	}
}

func TestRunWritesMacIconSet(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "master.png")
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 1024, 1024))); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "macos")
	if err := run(src, out); err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{16, 512, 1024} {
		path := filepath.Join(out, "botler-agent-icon-"+itoa(size)+".png")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("missing %s: %v", path, err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(raw))
		if err != nil || cfg.Width != size || cfg.Height != size {
			t.Errorf("%s = %v, %v; want %dx%d", path, cfg, err, size, size)
		}
	}
	icns, err := os.ReadFile(filepath.Join(out, "botler-agent.icns"))
	if err != nil || !bytes.HasPrefix(icns, []byte("icns")) {
		t.Fatalf("icns missing or invalid: %v", err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := []byte{}
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}
