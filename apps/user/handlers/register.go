package handlers

import (
	"net/http"

	"noah/apps/user/data/repos"

	"github.com/go-chi/chi/v5"
	"go.uber.org/fx"
)

type registerDeps struct {
	fx.In

	Mux *chi.Mux

	OAuthAccountRepo *repos.OAuthAccountRepo
	UserSessionRepo  *repos.UserSessionRepo
}

func DefaultRouter(w http.ResponseWriter, r *http.Request) {
	w.Write([]byte("welcome to user service\n"))
}

// Refer: https://google.aip.dev/158
func Register(deps registerDeps) {
	deps.Mux.Route("/apis/users", func(r chi.Router) {
		r.HandleFunc("/", DefaultRouter)

		r.HandleFunc("/oauth2/v1/callback", deps.UserAuth)
	})

	deps.Mux.HandleFunc("/apis/oauth2/v1/callback", deps.UserAuth)

	authHandler := NewAuthHandler(deps.OAuthAccountRepo, deps.UserSessionRepo)
	deps.Mux.Route("/api/v1/auth", func(r chi.Router) {
		r.Get("/github/login", authHandler.GitHubLogin)
		r.Get("/github/callback", authHandler.GitHubCallback)
		r.Get("/me", authHandler.Me)
		r.Post("/logout", authHandler.Logout)
	})
}
