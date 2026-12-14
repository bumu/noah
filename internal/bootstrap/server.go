package bootstrap

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"noah/pkg/configkit"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
)

type Server struct {
	mux    *chi.Mux
	server *http.Server
}

func New(mux *chi.Mux) *Server {
	addr := configkit.GlobalConfig.Addr
	if strings.TrimSpace(addr) == "" {
		addr = ":8080"
	}
	server := &Server{
		mux: mux,
		server: &http.Server{
			Addr:              addr,
			Handler:           mux,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			IdleTimeout:       60 * time.Second,
		},
	}

	return server
}

func isOriginAllowed(origin string, allowed []string) bool {
	trimmed := strings.TrimRight(strings.TrimSpace(origin), "/")
	if trimmed == "" {
		return false
	}
	for _, a := range allowed {
		if a == trimmed {
			return true
		}
	}
	return false
}

func NewMux() *chi.Mux {
	mux := chi.NewMux()
	mux.Use(middleware.Logger)
	mux.Use(middleware.Recoverer)

	// Clean path.
	mux.Use(middleware.CleanPath)

	// Basic CORS with explicit origin allowlist (required when AllowCredentials is true).
	mux.Use(cors.Handler(cors.Options{
		AllowOriginFunc: func(r *http.Request, origin string) bool {
			return isOriginAllowed(origin, configkit.ResolveAllowedCORSOrigins())
		},
		AllowedMethods: []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders: []string{
			"Accept", "Authorization", "Content-Type", "X-CSRF-Token", "X-Requested-With",
		},
		ExposedHeaders:   []string{"Link"},
		AllowCredentials: true,
		MaxAge:           300, // Maximum value not ignored by any of major browsers
	}))

	return mux
}

// Start runs the HTTP server.
func (s *Server) Start() error {
	fmt.Println("server start ", s.server.Addr)

	return s.server.ListenAndServe()
}

// Stop gracefully shuts down the HTTP server with a bounded timeout.
func (s *Server) Stop(ctx context.Context) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
	}
	return s.server.Shutdown(ctx)
}
