package bootstrap

import (
	"net/http"
	"net/http/httptest"
	"noah/pkg/configkit"
	"testing"
)

func TestNewServerConfiguresTimeouts(t *testing.T) {
	srv := New(NewMux())
	if srv.server.ReadHeaderTimeout <= 0 || srv.server.ReadTimeout <= 0 || srv.server.IdleTimeout <= 0 {
		t.Fatalf("expected non-zero server timeouts, got %+v", srv.server)
	}
}

func TestNewMuxCORSAllowlist(t *testing.T) {
	orig := configkit.GlobalConfig
	t.Cleanup(func() {
		configkit.GlobalConfig = orig
	})
	configkit.GlobalConfig = configkit.Config{
		CORS: configkit.CORS{
			AllowedOrigins: []string{"https://airdb.com"},
		},
	}

	mux := NewMux()
	mux.Get("/ping", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// Allowed origin receives ACAO header.
	reqOK := httptest.NewRequest(http.MethodGet, "/ping", nil)
	reqOK.Header.Set("Origin", "https://airdb.com")
	recOK := httptest.NewRecorder()
	mux.ServeHTTP(recOK, reqOK)
	if got := recOK.Header().Get("Access-Control-Allow-Origin"); got != "https://airdb.com" {
		t.Fatalf("allowed origin ACAO = %q, want https://airdb.com", got)
	}

	// Untrusted origin does NOT receive ACAO header.
	reqBad := httptest.NewRequest(http.MethodGet, "/ping", nil)
	reqBad.Header.Set("Origin", "https://evil.example.com")
	recBad := httptest.NewRecorder()
	mux.ServeHTTP(recBad, reqBad)
	if got := recBad.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("untrusted origin ACAO = %q, want empty", got)
	}
}
