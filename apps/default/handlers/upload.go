package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

const baseUploadPath = "./uploads"

func sanitizeUploadFilename(name string) (string, bool) {
	// Normalize Windows backslashes so filepath.Base strips all directory segments
	// consistently on Unix/macOS as well.
	normalized := strings.ReplaceAll(strings.TrimSpace(name), "\\", "/")
	base := filepath.Base(normalized)
	if base == "" || base == "." || base == ".." || strings.ContainsAny(base, "/\\\x00") {
		return "", false
	}
	return base, true
}

// curl -F "file=@README.md" aid.run/upload
func (deps registerDeps) UploadHandler(w http.ResponseWriter, r *http.Request) {
	// 1. Only allow POST
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	// 2. Limit file size (e.g., 10MB)
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)

	file, handler, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "Failed to parse uploaded file", http.StatusBadRequest)
		return
	}
	defer file.Close()

	safeFilename, ok := sanitizeUploadFilename(handler.Filename)
	if !ok {
		http.Error(w, "Invalid file name", http.StatusBadRequest)
		return
	}

	// 3. Generate UUID v7 (time-ordered)
	// Benefits of v7: file names are sorted by upload order on disk
	u, err := uuid.NewV7()
	if err != nil {
		http.Error(w, "Failed to generate UUID v7", http.StatusInternalServerError)
		return
	}
	fileID := u.String()

	// 4. Create save path: ./uploads/<uuid_v7>/<safeFilename>
	saveDir := filepath.Join(baseUploadPath, fileID)
	if err := os.MkdirAll(saveDir, 0o755); err != nil {
		http.Error(w, "Failed to create directory", http.StatusInternalServerError)
		return
	}

	dstPath := filepath.Join(saveDir, safeFilename)
	absSaveDir, err := filepath.Abs(saveDir)
	if err != nil {
		http.Error(w, "Failed to resolve save directory", http.StatusInternalServerError)
		return
	}
	absDstPath, err := filepath.Abs(dstPath)
	if err != nil || !isPathWithinDirectory(absDstPath, absSaveDir) {
		http.Error(w, "Invalid file name", http.StatusForbidden)
		return
	}

	dst, err := os.Create(dstPath)
	if err != nil {
		http.Error(w, "Failed to save file", http.StatusInternalServerError)
		return
	}
	defer dst.Close()

	// 5. Copy uploaded content to target file
	if _, err := io.Copy(dst, file); err != nil {
		http.Error(w, "Failed to write to file", http.StatusInternalServerError)
		return
	}

	// 6. Return result
	fmt.Printf("[log] Received file: %s, assigned ID: %s\n", safeFilename, fileID)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status": "success",
		"id":     fileID,
		"file":   safeFilename,
	})
}
