package admin2

import (
	"embed"
	"io/fs"
	"sync"

	"github.com/Nigel2392/go-django/contrib/admin/icons"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
)

var (
	//// go:embed assets/**
	adminFS embed.FS

	tplFS    fs.FS
	staticFS fs.FS
)

func init() {
	var err error
	tplFS, err = fs.Sub(adminFS, "assets/templates")
	if err != nil {
		panic(err)
	}

	staticFS, err = fs.Sub(adminFS, "assets/static")
	if err != nil {
		panic(err)
	}
}

var firstInit = sync.OnceFunc(func() {
	static.AddFS(staticFS, filesystem.MatchAnd(
		filesystem.MatchPrefix("admin/"),
		filesystem.MatchOr(
			filesystem.MatchExt(".css"),
			filesystem.MatchExt(".js"),
			filesystem.MatchExt(".png"),
			filesystem.MatchExt(".jpg"),
			filesystem.MatchExt(".jpeg"),
			filesystem.MatchExt(".svg"),
			filesystem.MatchExt(".gif"),
			filesystem.MatchExt(".ico"),
		),
	))

	if err := icons.Register(staticFS,
		"admin/icons/view.svg",
		"admin/icons/funnel.svg",
		"admin/icons/history.svg",
		"admin/icons/download.svg",
		"admin/icons/image.svg",
		"admin/icons/pulse.svg",
		"admin/icons/plus.svg",
		"admin/icons/trash.svg",
		"admin/icons/link.svg",
		"admin/icons/arrow-right.svg",
		"admin/icons/arrow-left.svg",
		"admin/icons/arrow-up.svg",
		"admin/icons/arrow-down.svg",
		"admin/icons/grip-horizontal.svg",
		"admin/icons/file-earmark.svg",
		"admin/icons/file-document.svg",
		"admin/icons/no-view.svg",

		"admin/icons/graph-up.svg",
		"admin/icons/save.svg",
		"admin/icons/graph-down.svg",
		"admin/icons/cash.svg",
		"admin/icons/calendar.svg",
		"admin/icons/cake.svg",
		"admin/icons/list.svg",
		"admin/icons/toggles.svg",
	); err != nil {
		panic(err)
	}
})
