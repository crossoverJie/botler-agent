// Command desktopicons derives the macOS app icon set from the square
// master icon.
//
// macOS draws Dock, Cmd-Tab and Finder icons on its own icon grid: an
// 820-point tile centered in a 1024-point canvas with a continuous-curve
// (superellipse) silhouette, leaving a transparent margin around it. An
// icon that fills its whole canvas looks larger and edgeless beside every
// other Mac app. This tool scales the master artwork into that grid, masks
// it with the superellipse, writes the PNG sizes and packs the .icns that
// mygo.json points macOS bundles at.
//
//	go run ./scripts/desktopicons
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"

	"golang.org/x/image/draw"
)

const (
	canvasSize = 1024
	tileSize   = 820
	// macOS's continuous-curve icon shape is a superellipse of exponent 5.
	superellipseN = 5.0
)

var sizes = []int{16, 24, 32, 48, 64, 128, 256, 512, 1024}

func main() {
	srcPath := flag.String("src", "cmd/botler-desktop/assets/botler-agent-icon-1024.png", "square master icon PNG")
	outDir := flag.String("out", "cmd/botler-desktop/assets/macos", "output directory")
	flag.Parse()

	if err := run(*srcPath, *outDir); err != nil {
		fmt.Fprintln(os.Stderr, "desktopicons:", err)
		os.Exit(1)
	}
}

func run(srcPath, outDir string) error {
	raw, err := os.ReadFile(srcPath)
	if err != nil {
		return err
	}
	src, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("decode %s: %w", srcPath, err)
	}
	if src.Bounds().Dx() != src.Bounds().Dy() {
		return fmt.Errorf("%s is not square (%dx%d)", srcPath, src.Bounds().Dx(), src.Bounds().Dy())
	}
	master := macIconGrid(src)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	encoded := make(map[int][]byte, len(sizes))
	for _, size := range sizes {
		img := resize(master, size)
		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestCompression}
		if err := enc.Encode(&buf, img); err != nil {
			return fmt.Errorf("encode %d: %w", size, err)
		}
		encoded[size] = buf.Bytes()
		path := filepath.Join(outDir, fmt.Sprintf("botler-agent-icon-%d.png", size))
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			return err
		}
	}
	icns, err := pngToICNS(encoded)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "botler-agent.icns"), icns, 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %d PNG sizes and botler-agent.icns to %s\n", len(sizes), outDir)
	return nil
}

// macIconGrid places src on macOS's 1024-point icon grid: the artwork is
// scaled to the 820-point tile, centered, and masked by the superellipse.
func macIconGrid(src image.Image) *image.RGBA {
	// Scale the artwork to the tile first so the mask works on tile pixels
	// at full resolution.
	tile := image.NewRGBA(image.Rect(0, 0, tileSize, tileSize))
	draw.CatmullRom.Scale(tile, tile.Bounds(), src, src.Bounds(), draw.Src, nil)

	out := image.NewRGBA(image.Rect(0, 0, canvasSize, canvasSize))
	offset := (canvasSize - tileSize) / 2
	for y := 0; y < canvasSize; y++ {
		for x := 0; x < canvasSize; x++ {
			// Pixel centers in tile coordinates; the tile spans
			// [offset, offset+tileSize) in the canvas.
			tx := float64(x) - float64(offset) + 0.5
			ty := float64(y) - float64(offset) + 0.5
			coverage := maskCoverage(tx, ty)
			if coverage <= 0 {
				continue
			}
			ix, iy := x-offset, y-offset
			var c color.RGBA
			if ix >= 0 && ix < tileSize && iy >= 0 && iy < tileSize {
				c = tile.RGBAAt(ix, iy)
			}
			a := float64(c.A) * coverage
			if a <= 0 {
				continue
			}
			// The color stays unassociated; only the silhouette changes.
			out.SetRGBA(x, y, color.RGBA{R: c.R, G: c.G, B: c.B, A: uint8(math.Round(a))})
		}
	}
	return out
}

// maskCoverage returns the fraction of the pixel centered at (tx, ty), in
// tile coordinates, inside the superellipse.
func maskCoverage(tx, ty float64) float64 {
	if tx < 0 || tx > tileSize || ty < 0 || ty > tileSize {
		return 0
	}
	const samples = 6
	inside := 0
	for sy := 0; sy < samples; sy++ {
		for sx := 0; sx < samples; sx++ {
			px := tx - 0.5 + (float64(sx)+0.5)/samples
			py := ty - 0.5 + (float64(sy)+0.5)/samples
			if insideSuperellipse(px, py) {
				inside++
			}
		}
	}
	return float64(inside) / float64(samples*samples)
}

func insideSuperellipse(x, y float64) bool {
	c := tileSize / 2.0
	u := math.Abs(x-c) / c
	v := math.Abs(y-c) / c
	return math.Pow(u, superellipseN)+math.Pow(v, superellipseN) <= 1
}

// resize scales img to size×size with a high-quality resampling kernel.
func resize(img image.Image, size int) *image.RGBA {
	if size == img.Bounds().Dx() {
		out := image.NewRGBA(image.Rect(0, 0, size, size))
		draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
		return out
	}
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.CatmullRom.Scale(out, out.Bounds(), img, img.Bounds(), draw.Src, nil)
	return out
}

// pngToICNS packs the PNG renditions into an .icns container (the same
// types MyGo's bundler reads): 16, 32, 64, 128, 256, 512 and 1024 pixels.
func pngToICNS(images map[int][]byte) ([]byte, error) {
	entries := []struct {
		kind string
		size int
	}{
		{"ic11", 32}, {"ic12", 64}, {"ic07", 128}, {"ic13", 256}, {"ic08", 256},
		{"ic14", 512}, {"ic09", 512}, {"ic10", 1024},
	}
	var body bytes.Buffer
	for _, e := range entries {
		data, ok := images[e.size]
		if !ok {
			return nil, fmt.Errorf("missing %dpx rendition for %s", e.size, e.kind)
		}
		body.WriteString(e.kind)
		if err := binary.Write(&body, binary.BigEndian, uint32(len(data)+8)); err != nil {
			return nil, err
		}
		body.Write(data)
	}
	var out bytes.Buffer
	out.WriteString("icns")
	if err := binary.Write(&out, binary.BigEndian, uint32(body.Len()+8)); err != nil {
		return nil, err
	}
	out.Write(body.Bytes())
	return out.Bytes(), nil
}
