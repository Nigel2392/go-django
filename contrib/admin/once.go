package admin

import (
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"sync"

	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/icons"
	srccomponents "github.com/Nigel2392/go-django/src/components"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-telepath/telepath"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/a-h/templ"
)

var (
	//go:embed assets/**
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

	static.AddFS(
		filesystem.Sub(telepath.TelepathJS, "static"),
		filesystem.MatchPrefix("telepath/"),
	)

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
		"admin/icons/shield.svg",
		"admin/icons/toggles.svg",
		"admin/icons/user.svg",
		"admin/icons/user-change.svg",
		"admin/icons/group.svg",
		"admin/icons/permissions.svg",
	); err != nil {
		panic(err)
	}

	srccomponents.Register("admin.header", func(level int, headingText, subText string, extra ...any) templ.Component {
		var comps []templ.Component
		for _, c := range extra {
			switch v := c.(type) {
			case templ.Component:
				comps = append(comps, v)
			case []templ.Component:
				if comps == nil {
					comps = v
				} else {
					comps = append(comps, v...)
				}
			default:
				panic(fmt.Sprintf(
					"unexpected component type: %T", c,
				))
			}
		}
		return components.Header(level, headingText, subText, comps...)
	})

	srccomponents.Register("admin.heading", components.Heading)
	srccomponents.Register("admin.heading1", components.Heading1)
	srccomponents.Register("admin.heading2", components.Heading2)
	srccomponents.Register("admin.heading3", components.Heading3)
	srccomponents.Register("admin.heading4", components.Heading4)
	srccomponents.Register("admin.heading5", components.Heading5)
	srccomponents.Register("admin.heading6", components.Heading6)

	srccomponents.Register("admin.button", components.NewButton)
	srccomponents.Register("admin.button.primary", components.ButtonPrimary)
	srccomponents.Register("admin.button.secondary", components.ButtonSecondary)
	srccomponents.Register("admin.button.success", components.ButtonSuccess)
	srccomponents.Register("admin.button.danger", components.ButtonDanger)
	srccomponents.Register("admin.button.warning", components.ButtonWarning)

	HOOK_TPL_MAIN_MENU.RegisterHook(0, func(adminSite *Admin, r *http.Request, items components.Items[menu.MenuItem]) {
		items.Append(&SearchMenuItem{
			Request:     r,
			Site:        adminSite,
			Placeholder: trans.T(r.Context(), "Search..."),
		})
	})

	HOOK_TPL_FOOTER_MENU.RegisterHook(0, func(adminSite *Admin, r *http.Request, items components.Items[menu.MenuItem]) {
		if adminSite == nil || adminSite.auth == nil {
			return
		}

		var user = authentication.Retrieve(r)
		var menuItem = &menu.Menu{
			Items: make([]menu.MenuItem, 0),
		}

		// Require an authenticated user before building account menu links so anonymous users do not receive account edit entries.
		if user != nil && user.IsAuthenticated() {
			if definer, ok := user.(attrs.Definer); ok {
				var editUrl, impl, err = adminSite.ModelURL(definer, URL_EDIT, attrs.PrimaryKey(r.Context(), definer))
				// Delegate account edit link visibility to the user model's PermissionTester so custom EditView permissions are enforced.
				var canEdit bool
				if modelDef := adminSite.FindDefinition(definer); modelDef != nil {
					canEdit = modelDef.PermissionTester().HasObjectPermission(r, user, PERM_EDIT)
				} else {
					canEdit = permissions.HasObjectPermission(r, user, adminSite.Permission(PERM_EDIT))
				}
				if impl && err == nil && canEdit {
					menuItem.Items = append(menuItem.Items, &menu.Item{
						ItemName: "user_change",
						Label:    trans.T(r.Context(), "Edit Account"),
						Logo: icons.Icon("icon-user-change", map[string]string{
							"width":  "32",
							"height": "32",
						}),
						Link: func() string {
							return editUrl
						},
					})
				}
			}
		}

		menuItem.Items = append(menuItem.Items, &menu.Item{
			ItemName: "logout",
			Label:    trans.T(r.Context(), "Logout"),
			Logo: templ.Raw(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" fill="currentColor" class="bi bi-box-arrow-right" viewBox="0 0 16 16">
							<!-- The MIT License (MIT) -->
							<!-- Copyright (c) 2011-2024 The Bootstrap Authors -->
						  	<path fill-rule="evenodd" d="M10 12.5a.5.5 0 0 1-.5.5h-8a.5.5 0 0 1-.5-.5v-9a.5.5 0 0 1 .5-.5h8a.5.5 0 0 1 .5.5v2a.5.5 0 0 0 1 0v-2A1.5 1.5 0 0 0 9.5 2h-8A1.5 1.5 0 0 0 0 3.5v9A1.5 1.5 0 0 0 1.5 14h8a1.5 1.5 0 0 0 1.5-1.5v-2a.5.5 0 0 0-1 0z"/>
						  	<path fill-rule="evenodd" d="M15.854 8.354a.5.5 0 0 0 0-.708l-3-3a.5.5 0 0 0-.708.708L14.293 7.5H5.5a.5.5 0 0 0 0 1h8.793l-2.147 2.146a.5.5 0 0 0 .708.708z"/>
						</svg>`),
			Link: func() string {
				return adminSite.Reverse("logout")
			},
		})

		items.Append(&menu.DropdownItem{
			ItemName: "account_details",
			Label:    trans.T(r.Context(), "Account Details"),
			Logo: icons.Icon("icon-user", map[string]string{
				"width":  "32",
				"height": "32",
			}),
			Menu: menuItem,
		})
	})
})
