package handlers

import (
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"go.uber.org/fx"
)

type registerDeps struct {
	fx.In

	Mux *chi.Mux
}

func requireLoopbackOrPprofEnabled(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(strings.TrimSpace(os.Getenv("ENABLE_PPROF")), "true") {
			next.ServeHTTP(w, r)
			return
		}
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		ip := net.ParseIP(strings.TrimSpace(host))
		if ip == nil || !ip.IsLoopback() {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func Register(deps registerDeps) {
	deps.Mux.Route("/", func(r chi.Router) {
		r.Get("/", deps.DefaultHandler)
		r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("ok\n"))
		})
		r.Get("/help", deps.ListApisHandler)
		r.Get("/apis", deps.ListApisHandler)
		r.Get("/info", deps.EchoHandler)
		r.Post("/upload", deps.UploadHandler)
		r.Get("/downloads/*", deps.DownloadHandler)
		r.Get("/dl/*", deps.DownloadHandler)

		// 兼容 IPv4 + IPv6 的路由参数（chi 支持复合正则）
		r.Get("/{ip:([0-9.]+)|([0-9a-fA-F:]+)}/json", deps.IpJsonHandler)
		r.Get("/json", deps.IpJsonHandler)

		r.Get("/echo", deps.EchoHandler)
		r.Post("/echo", deps.EchoHandler)
		r.Get("/*", deps.NotFoundHandler)
		r.Post("/*", deps.NotFoundHandler)

	})

	// Internal management apis.
	deps.Mux.Route("/internal", func(r chi.Router) {
		r.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte("ok\n"))
		})

		r.Group(func(pr chi.Router) {
			pr.Use(requireLoopbackOrPprofEnabled)
			pr.Mount("/debug", middleware.Profiler())
		})
	})
}
