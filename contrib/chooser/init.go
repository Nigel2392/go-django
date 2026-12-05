package chooser

import (
	"embed"
	"sync"

	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
)

//go:embed assets/**
var choosersFS embed.FS

var onceReady = sync.OnceFunc(func() {
	var (
		templateFS = filesystem.Sub(choosersFS, "assets/templates")
		staticFS   = filesystem.Sub(choosersFS, "assets/static")
	)

	tpl.Add(tpl.Config{
		AppName: "chooser",
		FS:      templateFS,
		Bases: []string{
			"chooser/modal/skeleton.tmpl",
			"chooser/modal/controls.tmpl",
			"chooser/modal/modal.tmpl",
		},
	})

	static.AddFS(staticFS, filesystem.MatchAnd(
		filesystem.MatchPrefix("chooser/"),
		filesystem.MatchOr(
			filesystem.MatchExt(".css"),
			filesystem.MatchExt(".js"),
			filesystem.MatchExt(".png"),
			filesystem.MatchExt(".jpg"),
		),
	))
})
