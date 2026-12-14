package handlers

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestSanitizeUploadFilename(t *testing.T) {
	cases := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"report.pdf", "report.pdf", true},
		{"../../etc/passwd", "passwd", true},
		{`..\..\windows\system.ini`, "system.ini", true},
		{`quoted"name.txt`, `quoted"name.txt`, true},
		{"..", "", false},
		{".", "", false},
		{"   ", "", false},
		{"", "", false},
	}

	for _, tc := range cases {
		got, ok := sanitizeUploadFilename(tc.in)
		if ok != tc.wantOK || got != tc.want {
			t.Fatalf("sanitizeUploadFilename(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestExtractDownloadFilename(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"/downloads/a.txt", "a.txt"},
		{"/downloads/sub/very-long-filename.tar.gz", "sub/very-long-filename.tar.gz"},
		{"/dl/a.txt", "a.txt"},
		{"/dl/very-long-filename-longer-than-downloads-prefix.tar.gz", "very-long-filename-longer-than-downloads-prefix.tar.gz"},
		{"/other/file.txt", ""},
	}
	for _, tc := range cases {
		if got := extractDownloadFilename(tc.path); got != tc.want {
			t.Fatalf("extractDownloadFilename(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestIsPathWithinDirectory(t *testing.T) {
	base := t.TempDir()
	if !isPathWithinDirectory(filepath.Join(base, "file.txt"), base) {
		t.Fatal("expected child file to be within directory")
	}
	if !isPathWithinDirectory(filepath.Join(base, "sub", "file.txt"), base) {
		t.Fatal("expected nested file to be within directory")
	}
	if isPathWithinDirectory(base, base) {
		t.Fatal("expected base directory itself to be rejected")
	}
	if isPathWithinDirectory(filepath.Join(base, "..", "escape.txt"), base) {
		t.Fatal("expected parent traversal to be rejected")
	}
	if isPathWithinDirectory(base+"-sibling/file.txt", base) {
		t.Fatal("expected sibling prefix directory to be rejected")
	}
}

func TestPprofRestrictedToLoopback(t *testing.T) {
	t.Setenv("ENABLE_PPROF", "")

	mux := chi.NewMux()
	Register(registerDeps{Mux: mux})

	// External remote address must be blocked even if X-Forwarded-For is spoofed.
	reqExt := httptest.NewRequest(http.MethodGet, "/internal/debug/pprof/", nil)
	reqExt.RemoteAddr = "203.0.113.10:54321"
	reqExt.Header.Set("X-Forwarded-For", "127.0.0.1")
	recExt := httptest.NewRecorder()
	mux.ServeHTTP(recExt, reqExt)
	if recExt.Code != http.StatusForbidden {
		t.Fatalf("external pprof status = %d, want 403", recExt.Code)
	}

	// Loopback remote address is allowed.
	reqLocal := httptest.NewRequest(http.MethodGet, "/internal/debug/pprof/", nil)
	reqLocal.RemoteAddr = "127.0.0.1:54321"
	recLocal := httptest.NewRecorder()
	mux.ServeHTTP(recLocal, reqLocal)
	if recLocal.Code != http.StatusOK {
		t.Fatalf("loopback pprof status = %d, want 200", recLocal.Code)
	}
}
