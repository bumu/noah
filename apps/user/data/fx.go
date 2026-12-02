package data

import (
	"noah/apps/user/data/repos"

	"go.uber.org/fx"
)

func FxOptions() fx.Option {
	return fx.Options(
		fx.Provide(
			repos.NewOAuthAccountRepo,
			repos.NewUserSessionRepo,
		),
	)
}
