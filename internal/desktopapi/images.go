package desktopapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/crossoverJie/botler-agent/internal/paths"
)

var allowedImageExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true,
}

// handleImage serves one image file from DATA_ROOT for the desktop timeline. The path is checked
// by paths.SafePath and the response is limited to image content under maxImageBytes.
func (s *Server) handleImage(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	if rel == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}
	if !allowedImageExts[strings.ToLower(filepath.Ext(rel))] {
		writeError(w, http.StatusBadRequest, "unsupported image type")
		return
	}
	abs, err := paths.SafePath(rel, paths.Options{})
	if err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	info, err := os.Stat(abs)
	if err != nil || !info.Mode().IsRegular() {
		writeError(w, http.StatusNotFound, "image not found")
		return
	}
	if info.Size() <= 0 || info.Size() > maxImageBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "image size is not supported")
		return
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "read image failed")
		return
	}
	mimeType := http.DetectContentType(raw)
	if !strings.HasPrefix(mimeType, "image/") {
		writeError(w, http.StatusBadRequest, "file is not an image")
		return
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}
