package auditlogs

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/icons"
	"github.com/Nigel2392/go-django/contrib/auth/users"
	"github.com/Nigel2392/go-django/contrib/filters"
	"github.com/Nigel2392/go-django/contrib/reports"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/pagination"
	"github.com/Nigel2392/go-django/src/core/secrets/safety"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/forms/widgets"
	"github.com/Nigel2392/go-django/src/forms/widgets/options"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/hosts"
	"github.com/a-h/templ"

	"embed"
)

type AuditLogs struct {
	*apps.DBRequiredAppConfig
}

var Logs *AuditLogs = &AuditLogs{
	DBRequiredAppConfig: apps.NewDBAppConfig("auditlogs"),
}

//go:embed assets/*
var templateFileSys embed.FS

//go:embed migrations/*
var migrationFileSys embed.FS

func NewAppConfig() django.AppConfig {
	Logs.Deps = []string{
		"reports",
	}

	MODEL := registry.defaultEntry

	Logs.ModelObjects = []attrs.Definer{
		MODEL,
	}

	Logs.Init = func(settings django.Settings, db drivers.Database) error {

		if !django.AppInstalled("migrator") {
			var schemaEditor, err = migrator.GetSchemaEditor(db.Driver())
			if err != nil {
				return fmt.Errorf("failed to get schema editor: %w", err)
			}

			var table = migrator.NewModelTable(MODEL)
			if err := schemaEditor.CreateTable(context.Background(), table, true); err != nil {
				return fmt.Errorf("failed to create pages table: %w", err)
			}

			for _, index := range table.Indexes() {
				if err := schemaEditor.AddIndex(context.Background(), table, index, true); err != nil {
					return fmt.Errorf("failed to create index %s: %w", index.Name(), err)
				}
			}
		}

		reports.RegisterMenuItem(func(r *http.Request) []menu.MenuItem {
			var auditLogItem = &menu.Item{
				Label: trans.T(r.Context(), "Audit Logs"),
				// Hide the Audit Logs menu entry when the user lacks auditlogs:list permission.
				Hidden: !permissions.HasPermission(r, "auditlogs:list"),
				Logo: icons.Icon("icon-shield", map[string]string{
					"width":  "16",
					"height": "16",
				}),
				Link: func() string {
					return admin.AdminSite.Reverse(Logs.AppName)
				},
			}

			return []menu.MenuItem{auditLogItem}
		})

		admin.HOOK_HOME_DISPLAY_PANELS.RegisterHook(4, func(r *http.Request, a *admin.Admin) []admin.DisplayPanel {
			return []admin.DisplayPanel{{
				IconName: "icon-pulse",
				IsShown: func(r *http.Request) bool {
					return permissions.HasPermission(r, "auditlogs:list")
				},
				Title: func(ctx context.Context, count int64) string {
					return trans.P(ctx, "Event", "Events", count)
				},
				QuerySet: func(r *http.Request) *queries.QuerySet[attrs.Definer] {
					return queries.GetQuerySet[attrs.Definer](MODEL)
				},
				URL: func(r *http.Request) string {
					return a.Reverse(Logs.AppName)
				},
			}}
		})

		if contenttypes.DefinitionForObject(&Entry{}) == nil {
			contenttypes.Register(&contenttypes.ContentTypeDefinition{
				ContentObject:  &Entry{},
				GetObject:      func() any { return &Entry{} },
				GetLabel:       trans.S("Audit Log"),
				GetPluralLabel: trans.S("Audit Logs"),
			})
		}

		err := admin.AdminSite.Register(NewAdminApp())

		if err != nil {
			logger.Warnf(context.Background(),

				"auditlogs: admin registration skipped: %v", err)
		}

		return nil
	}

	var tplFS, err = fs.Sub(templateFileSys, "assets/templates")
	if err != nil {
		panic(err)
	}

	sFs, err := fs.Sub(templateFileSys, "assets/static")
	if err != nil {
		panic(err)
	}

	static.AddFS(
		sFs, filesystem.MatchAnd(
			filesystem.MatchPrefix("auditlogs/"),
			filesystem.MatchOr(
				filesystem.MatchSuffix(".css"),
				filesystem.MatchSuffix(".js"),
			),
		),
	)

	core.SIGNAL_LOGIN_FAILED.Listen(context.Background(), func(ctx context.Context, s signals.Signal[*http.Request], r *http.Request) error {
		var logData = make(map[string]interface{})
		var newData = make(url.Values, len(r.Form))
		for k, v := range r.Form {
			if safety.IsSecretField(r.Context(), k) {
				newData[k] = []string{"**********"}
			} else {
				newData[k] = slices.Clone(v)
			}
		}

		logData["form"] = newData
		logData["host"] = hosts.GetHost(r)
		logData["ip"] = django.GetIP(r)

		if _, err := Log(r.Context(), "auth.login_failed", logger.ERR, nil, logData); err != nil {
			logger.Warn(ctx,

				err)
		}

		return nil
	})

	registerAdminHooks()

	RegisterDefinition("auth.login_failed", &loginFailedDefinition{})

	if adminTpl := admin.AdminSite.Templates(); adminTpl != nil {
		Logs.TemplateConfig = &tpl.Config{
			AppName: Logs.AppName,
			FS: filesystem.NewMultiFS(
				filesystem.NewMatchFS(
					tplFS,
					filesystem.MatchAnd(
						filesystem.MatchPrefix("auditlogs/"),
						filesystem.MatchOr(
							filesystem.MatchSuffix(".tmpl"),
						),
					),
				),
				filesystem.NewMatchFS(
					adminTpl.FS,
					adminTpl.Matches,
				),
			),
			Bases: adminTpl.Bases,
			Funcs: adminTpl.Funcs,
		}
	}

	Logs.Ready = func() error {
		return nil
	}

	return &migrator.MigratorAppConfig{
		AppConfig: Logs,
		MigrationFS: filesystem.Sub(
			migrationFileSys, "migrations/auditlogs",
		),
	}
}

func NewAdminApp() admin.App {
	return &auditLogsAdminApp{
		Application: &admin.Application{
			Name:  Logs.AppName,
			Label: trans.S("Audit Logs"),
		},
	}
}

type auditLogsAdminApp struct {
	*admin.Application
	adminSite *admin.Admin
}

func (a *auditLogsAdminApp) OnRegister(adm *admin.Admin) error {
	a.adminSite = adm
	return a.Application.OnRegister(adm)
}

func (a *auditLogsAdminApp) GetMenuItem(r *http.Request) menu.MenuItem {
	return nil
}

func (a *auditLogsAdminApp) Register(opts admin.ModelConfigOrModel) (admin.Model, error) {
	if cfg, ok := opts.(admin.ModelConfig); ok {
		m, err := cfg.Bind(a.adminSite, a)
		if err != nil {
			return nil, err
		}
		return a.Application.Register(m)
	}
	return a.Application.Register(opts)
}

func (a *auditLogsAdminApp) BuildRouting(rt mux.Multiplexer) {
	adm := a.adminSite
	if adm == nil {
		adm = admin.AdminSite
	}
	appRoute := rt.Handle(
		mux.ANY,
		fmt.Sprintf("/%s", a.GetName()),
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auditLogViewForAdmin(adm, w, r)
		}),
		a.GetName(),
	)
	if a.Routing != nil {
		a.Routing(appRoute, a)
	}
}

func auditLogViewForAdmin(adminSite *admin.Admin, w http.ResponseWriter, r *http.Request) {

	if !permissions.HasPermission(r, "auditlogs:list") {
		except.Fail(
			http.StatusForbidden,
			"Permission denied",
		)
		return
	}

	var adminCtx = adminSite.NewContext(r, nil)

	var filter = filters.NewFilters[LogEntry](
		r.Context(), "filters",
	)

	var MODEL = registry.defaultEntry

	filter.Add(&filters.BaseFilterSpec[*queries.QuerySet[LogEntry]]{
		SpecName: "type",
		FormField: fields.CharField(fields.Widget(
			options.NewSelectInput(nil, func(ctx context.Context) []widgets.Option {
				var vals, err = queries.
					GetQuerySet(MODEL).
					Filter("Type__isnull", false).
					Distinct().
					OrderBy("Type").
					ValuesList("Type")
				if err != nil {
					logger.Errorf(ctx,

						"Failed to get types for audit logs: %v", err)
					except.Fail(
						http.StatusInternalServerError,
						"Failed to get types for audit logs",
					)
					return nil
				}

				var opts = make([]widgets.Option, len(vals))
				for i, val := range vals {
					if len(val) == 0 {
						continue
					}

					var v = reflect.ValueOf(val[0]).String()
					var def = DefinitionForType(v)
					if def == nil {
						def = SimpleDefinition()
					}

					opts[i] = &widgets.FormOption{
						OptValue: v,
						OptLabel: def.TypeLabel(r, v),
					}
				}

				return opts
			}, options.IncludeBlank(true)),
		)),
		Apply: func(req *http.Request, value interface{}, object *queries.QuerySet[LogEntry]) (*queries.QuerySet[LogEntry], error) {
			if fields.IsZero(value) {
				return object, nil
			}

			return object.Filter("Type", value), nil
		},
	})

	filter.Add(&filters.BaseFilterSpec[*queries.QuerySet[LogEntry]]{
		SpecName:  "object_id",
		FormField: fields.CharField(),
		Apply: func(req *http.Request, value interface{}, object *queries.QuerySet[LogEntry]) (*queries.QuerySet[LogEntry], error) {
			if fields.IsZero(value) {
				return object, nil
			}

			return object.Filter(
				expr.Q("ObjectID", drivers.JSON[any]{Data: value}).Or(
					expr.Q("ObjectID", value),
				),
			), nil
		},
	})

	filter.Add(&filters.BaseFilterSpec[*queries.QuerySet[LogEntry]]{
		SpecName: "content_type",
		FormField: fields.CharField(fields.Widget(
			options.NewSelectInput(nil, func(ctx context.Context) []widgets.Option {
				var vals, err = queries.
					GetQuerySet(MODEL).
					Distinct().
					Filter(expr.Q("ContentType", "").Not(true)).
					ValuesList("ContentType")
				if err != nil {
					logger.Errorf(ctx,

						"Failed to get content types for audit logs: %v", err)
					except.Fail(
						http.StatusInternalServerError,
						"Failed to get content types for audit logs",
					)
					return nil
				}

				var opts = make([]widgets.Option, len(vals))
				for i, val := range vals {
					var cType = val[0].(*contenttypes.BaseContentType[interface{}])
					opts[i] = &widgets.FormOption{
						OptValue: cType.ShortTypeName(),
						OptLabel: trans.T(r.Context(), cType.Model()),
					}
				}

				return opts
			}, options.IncludeBlank(true)),
		)),
		Apply: func(req *http.Request, value interface{}, object *queries.QuerySet[LogEntry]) (*queries.QuerySet[LogEntry], error) {
			if fields.IsZero(value) {
				return object, nil
			}

			return object.Filter("ContentType__endswith", value), nil
		},
	})

	filter.Add(&filters.BaseFilterSpec[*queries.QuerySet[LogEntry]]{
		SpecName: "user",
		FormField: fields.CharField(fields.Widget(
			options.NewSelectInput(nil, func(ctx context.Context) []widgets.Option {
				var userModelDef = users.GetUserModel()
				var userModel = userModelDef.
					ContentType().
					New().(users.User)

				var meta = attrs.GetModelMeta(userModel)
				var defs = meta.Definitions()
				var pkField = defs.Primary()

				var rowCnt, rowIter, err = queries.
					GetQuerySet(userModel).
					Filter(
						fmt.Sprintf("%s__in", pkField.Name()),
						queries.Objects(MODEL).
							Select("User").
							Distinct(),
					).
					Distinct().
					IterAll()
				if err != nil {
					logger.Errorf(ctx,

						"Failed to get users for audit logs: %v", err)
					except.Fail(
						http.StatusInternalServerError,
						"Failed to get users for audit logs",
					)
					return nil
				}

				var idx = 0
				var opts = make([]widgets.Option, rowCnt)
				for row, err := range rowIter {
					if err != nil {
						logger.Errorf(ctx,

							"Failed to iterate users for audit logs: %v", err)
						except.Fail(
							http.StatusInternalServerError,
							"Failed to iterate users for audit logs",
						)
						return nil
					}

					opts[idx] = &widgets.FormOption{
						OptValue: attrs.ToString(attrs.PrimaryKey(r.Context(), row.Object)),
						OptLabel: attrs.ToString(row.Object),
					}

					idx++
				}

				return opts
			}, options.IncludeBlank(true)),
		)),
		Apply: func(req *http.Request, value interface{}, object *queries.QuerySet[LogEntry]) (*queries.QuerySet[LogEntry], error) {
			if fields.IsZero(value) {
				return object, nil
			}

			return object.Filter("User", value), nil
		},
	})

	filter.Add(&filters.BaseFilterSpec[*queries.QuerySet[LogEntry]]{
		SpecName: "level",
		FormField: fields.CharField(fields.Widget(
			options.NewSelectInput(nil, func(ctx context.Context) []widgets.Option {
				return []widgets.Option{
					&widgets.FormOption{OptValue: logger.DBG.String(), OptLabel: trans.T(r.Context(), "Debug")},
					&widgets.FormOption{OptValue: logger.INF.String(), OptLabel: trans.T(r.Context(), "Info")},
					&widgets.FormOption{OptValue: logger.WRN.String(), OptLabel: trans.T(r.Context(), "Warning")},
					&widgets.FormOption{OptValue: logger.ERR.String(), OptLabel: trans.T(r.Context(), "Error")},
				}
			}, options.IncludeBlank(true)),
		)),
		Apply: func(req *http.Request, value interface{}, object *queries.QuerySet[LogEntry]) (*queries.QuerySet[LogEntry], error) {
			if fields.IsZero(value) {
				return object, nil
			}

			var level, err = logger.ParseLogLevel(value.(string))
			if err != nil {
				return nil, errors.Wrapf(err, "Invalid log level: %v", value)
			}
			return object.Filter("Level", logger.LogLevel(level)), nil
		},
	})

	filter.Form().Ordering([]string{
		"type",
		"level",
		"user",
		"content_type",
		"object_id",
	})

	var err error
	var qs = queries.
		GetQuerySet[LogEntry](MODEL).
		SelectRelated("User").
		OrderBy("-Timestamp")

	qs, err = filter.Filter(r, r.URL.Query(), qs)
	if err != nil && !errors.Is(err, filters.ErrForm) {
		logger.Errorf(r.Context(),

			"Failed to filter audit logs: %v", err)
		except.Fail(
			http.StatusInternalServerError,
			"Failed to filter audit logs",
		)
		return
	}

	var exportMixin = &list.ListExportMixin[LogEntry]{
		Model:  MODEL,
		Export: list.ExportCSV[LogEntry],
	}

	w, r, err = exportMixin.Hijack(w, r, nil, qs, adminCtx)
	if err != nil {
		logger.Errorf(r.Context(),

			"Failed to hijack response for audit logs export: %v", err)
		except.Fail(
			http.StatusInternalServerError,
			"Failed to hijack response for audit logs export",
		)
		return
	}

	if w == nil || r == nil {
		return
	}

	var paginator = pagination.Paginator[[]LogEntry, LogEntry]{
		Context: r.Context(),
		GetObject: func(l LogEntry) LogEntry {
			return Define(r, l)
		},
		GetObjects: func(i1, i2 int) ([]LogEntry, error) {
			objectRows, err := qs.
				Offset(i2).
				Limit(i1).
				All()

			if err != nil {
				return nil, err
			}

			var objects = make([]LogEntry, len(objectRows))
			for i, row := range objectRows {
				objects[i] = row.Object
			}

			return objects, nil
		},
		GetCount: func() (int, error) {
			var count, err = qs.Count()
			if err != nil {
				return 0, errors.Wrap(err, "Failed to count audit logs")
			}
			return int(count), nil
		},
		Amount: 25,
	}

	var amount, _ = strconv.Atoi(r.URL.Query().Get("amount"))
	if amount < 1 {
		amount = 25
	}

	paginator.Amount = amount

	var pageNum = pagination.GetPageNum(
		r.URL.Query().Get("page"),
	)

	if pageNum < 1 {
		pageNum = 1
	}

	page, err := paginator.Page(pageNum)
	if err != nil && !errors.Is(err, errors.NoRows) {
		logger.Errorf(r.Context(),

			"Failed to retrieve audit logs: %v", err)
		except.Fail(
			http.StatusInternalServerError,
			"Failed to retrieve audit logs",
		)
		return
	}

	//var definitions = make([]*BoundDefinition, page.Count())
	//for i, log := range page.Results() {
	//	definitions[i] = Define(r, log)
	//}

	adminCtx.Set("paginator", page)
	adminCtx.Set("form", filter.Form())
	adminCtx.Set(
		"actionURL",
		adminSite.Reverse(
			Logs.AppName,
		),
	)

	var query = r.URL.Query()
	query.Set("_export", "1")
	var downloadURL = fmt.Sprintf("%s?%s",
		adminSite.Reverse(Logs.AppName),
		query.Encode(),
	)

	adminCtx.SetPage(admin.PageOptions{
		TitleFn: trans.S("Audit Logs"),
		// SubtitleFn: trans.S("View all audit logs"),
		SidePanels: &menu.SidePanels{
			ActivePanel: "filters",
			Panels: []menu.SidePanel{
				admin.SidePanelFilters(r, filter, page),
			},
		},
		Actions: []admin.Action{
			{
				Icon:  "icon-download",
				Title: trans.T(r.Context(), "Download CSV"),
				URL:   downloadURL,
			},
		},
		HeaderActions: []templ.Component{
			components.NewShowableComponent(nil, templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
				var q = maps.Clone(r.URL.Query())
				q.Del("page")
				q.Del("amount")

				w.Write([]byte(`<form method="GET" action="`))
				w.Write([]byte(adminSite.Reverse(Logs.AppName)))
				w.Write([]byte("?"))
				w.Write([]byte(q.Encode()))
				w.Write([]byte(`" class="auditlogs-amount-form form-field">`))

				for k, v := range q {
					if len(v) > 0 {
						w.Write([]byte(`<input type="hidden" name="`))
						w.Write([]byte(k))
						w.Write([]byte(`" value="`))
						w.Write([]byte(v[0]))
						w.Write([]byte(`">`))
					}
				}

				w.Write([]byte(`<select name="amount" onchange="this.form.submit()">`))
				for _, v := range []int{15, 25, 50, 100} {
					var selectedText string
					if v == amount {
						selectedText = ` selected`
					}

					fmt.Fprintf(w, `<option value="%d"%s>%d</option>`, v, selectedText, v)
				}
				w.Write([]byte(`</select>`))
				w.Write([]byte(`</form>`))
				return nil
			})),
		},
	})

	if err := tpl.FRender(w, adminCtx, adminSite.Name(), "auditlogs/views/logs.tmpl"); err != nil {
		logger.Errorf(r.Context(),

			"Failed to render audit logs template: %v", err)
		return
	}
}
