package main

import (
	"bytes"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"math"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	// uploadImageMaxSide is the longest side an image is sent with; a larger
	// pasted or picked picture is scaled down before upload.
	uploadImageMaxSide = 2048
	// uploadImageKeepBytes is below which an image already within the side
	// limit is sent as-is without decoding it.
	uploadImageKeepBytes = 1 << 20
	// uploadImageMaxBytes mirrors the backend's per-image limit.
	uploadImageMaxBytes = 8 << 20
	uploadJPEGQuality   = 85
)

// prepareUploadImage shrinks and re-encodes an oversized image before it is
// base64-uploaded over a possibly slow Tailscale link. Images already small
// enough are returned untouched.
func prepareUploadImage(data []byte, mimeType string) ([]byte, string) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return data, mimeType
	}
	if cfg.Width <= uploadImageMaxSide && cfg.Height <= uploadImageMaxSide && len(data) <= uploadImageKeepBytes {
		return data, mimeType
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return data, mimeType
	}
	width, height := cfg.Width, cfg.Height
	scale := 1.0
	if width > uploadImageMaxSide || height > uploadImageMaxSide {
		scale = min(float64(uploadImageMaxSide)/float64(width), float64(uploadImageMaxSide)/float64(height))
	}
	newWidth := max(int(math.Round(float64(width)*scale)), 1)
	newHeight := max(int(math.Round(float64(height)*scale)), 1)
	scaled := image.NewRGBA(image.Rect(0, 0, newWidth, newHeight))
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), img, img.Bounds(), xdraw.Src, nil)

	primary, primaryMime := encodeUploadImage(scaled, mimeType == "image/png")
	if len(primary) == 0 {
		return data, mimeType
	}
	best, bestMime := primary, primaryMime
	// A PNG screenshot that stays too large for the backend (or grew) gets a
	// JPEG fallback; take whichever is smaller.
	if bestMime == "image/png" && (len(best) > uploadImageMaxBytes || len(best) >= len(data) && len(data) <= uploadImageMaxBytes) {
		if fallback, fallbackMime := encodeUploadImage(scaled, false); len(fallback) > 0 && len(fallback) < len(best) {
			best, bestMime = fallback, fallbackMime
		}
	}
	if len(best) >= len(data) && len(data) <= uploadImageMaxBytes {
		return data, mimeType
	}
	return best, bestMime
}

func encodeUploadImage(img image.Image, asPNG bool) ([]byte, string) {
	var buf bytes.Buffer
	if asPNG {
		if err := png.Encode(&buf, img); err != nil {
			return nil, ""
		}
		return buf.Bytes(), "image/png"
	}
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: uploadJPEGQuality}); err != nil {
		return nil, ""
	}
	return buf.Bytes(), "image/jpeg"
}
