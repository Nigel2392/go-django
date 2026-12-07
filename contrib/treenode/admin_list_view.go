package treenode

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/columns"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/filters"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/pagination"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/versatile/embedders"
	"github.com/a-h/templ"
)

type treeParentContextKey struct{}

func contextWithTreeParent[T Model](c context.Context, parent T) context.Context {
	return context.WithValue(c, treeParentContextKey{}, parent)
}

func treeParentFromContext[T Model](c context.Context) (T, bool) {
	p, ok := c.Value(treeParentContextKey{}).(T)
	return p, ok
}

type TreeNodeListView[T Model] struct {
	Admin       *admin.Admin
	Model       *TreeNodeModel[T]
	ForChildren bool

	MutationURLEmbedders   *embedders.MethodRegistry[admin.View_List_MutationURLEmbeddersFunc[T]]
	BulkActionsEmbedders   *embedders.MethodRegistry[admin.View_List_BulkActionsEmbeddersFunc[T]]
	MixinEmbedders         *embedders.MethodRegistry[admin.View_List_MixinEmbeddersFunc[T]]
	HeaderActionsEmbedders *embedders.MethodRegistry[admin.View_List_HeaderActionsEmbeddersFunc[T]]
}

func (v TreeNodeListView[T]) ViewForServe() views.View {
	v.MutationURLEmbedders = admin.View_List_MutationURLEmbedders(v.Model.GetObject().(T))
	v.BulkActionsEmbedders = admin.View_List_BulkActionsEmbedders(v.Model.GetObject().(T))
	v.MixinEmbedders = admin.View_List_MixinEmbedders(v.Model.GetObject().(T))
	v.HeaderActionsEmbedders = admin.View_List_HeaderActionsEmbedders(v.Model.GetObject().(T))
	return v
}

func (v TreeNodeListView[T]) ServeXXX(w http.ResponseWriter, req *http.Request) {}

func (v TreeNodeListView[T]) Setup(w http.ResponseWriter, req *http.Request) (http.ResponseWriter, *http.Request) {
	viewPerm := fmt.Sprintf("%s:view_list", v.Admin.Name())

	if v.ForChildren {
		parent, ok := v.resolveParent(w, req)
		if !ok {
			return nil, nil
		}
		if !permissions.HasObjectPermission(req, parent, viewPerm) {
			v.Admin.Redirects.Login(w, req, req.URL.Path)
			return nil, nil
		}
		req = req.WithContext(contextWithTreeParent(req.Context(), parent))
	} else {
		if !permissions.HasObjectPermission(req, v.Model.GetObject(), viewPerm) {
			v.Admin.Redirects.Login(w, req, req.URL.Path)
			return nil, nil
		}
	}

	if v.Admin.CanModelURL(v.Model.self(), admin.URL_EDIT) &&
		permissions.HasObjectPermission(req, v.Model.GetObject(), fmt.Sprintf("%s:edit", v.Admin.Name())) {
		req = req.WithContext(list.SetAllowListEdit(req.Context(), true))
	}

	return w, req
}

func (v TreeNodeListView[T]) resolveParent(w http.ResponseWriter, req *http.Request) (T, bool) {
	var zero T
	id := mux.Vars(req).Get(TreeNodeIDVariableName)
	if id == "" {
		except.Fail(http.StatusNotFound, trans.T(req.Context(), "node id is required"))
		return zero, false
	}

	parent, err := NewTreeQuerySet(v.Model.modelObj()).WithContext(req.Context()).GetNodeByID(id)
	if err != nil {
		except.Fail(http.StatusNotFound, trans.T(req.Context(), "node %q not found", id))
		return zero, false
	}

	return parent, true
}

func (v TreeNodeListView[T]) Bind(w http.ResponseWriter, req *http.Request) (views.View, error) {
	var (
		opts   = v.Model.Options.List
		parent T
		hasPar bool
	)

	if v.ForChildren {
		parent, hasPar = treeParentFromContext[T](req.Context())
		if !hasPar {
			var ok bool
			parent, ok = v.resolveParent(w, req)
			if !ok {
				return nil, except.RaiseNotFound("node not found")
			}
		}
	}

	currentURL := v.currentURL(req, parent)
	listCols, sortBuilder, err := v.getListColumns(req, currentURL)
	if err != nil {
		logger.Errorf("Failed to retrieve treenode list columns: %v", err)
		return nil, except.Fail(
			http.StatusInternalServerError,
			trans.T(req.Context(), "Failed to retrieve list columns"),
		)
	}

	qs := v.getQuerySet(req, parent)

	var filterForm *filters.Filters[T]
	if len(opts.Filters) > 0 {
		filterForm = filters.NewFilters[T](req.Context(), "filters")
		for _, f := range opts.Filters {
			filterForm.Add(f)
		}

		qs, err = filterForm.Filter(req, req.URL.Query(), qs)
		if err != nil {
			return nil, errors.Wrapf(err, "%T.Bind/Filters", v)
		}
	}

	qs = sortBuilder.Sort(qs, req.URL.Query()["sort"])

	var amount = opts.PerPage
	if amount == 0 {
		amount = 25
	}

	var parentNode T
	var hasParentNode bool
	if v.ForChildren && !parent.TreeNodeObject().IsRoot() {
		tn := parent.TreeNodeObject()
		pn, err := NewTreeQuerySet(v.Model.modelObj()).WithContext(req.Context()).ParentNode(tn.Path, int(tn.Depth))
		if err == nil {
			parentNode = pn
			hasParentNode = true
		}
	}

	var modelBulkActions = opts.BulkActions

	if v.BulkActionsEmbedders != nil {
		err = v.BulkActionsEmbedders.Call(
			v.Model.GetObject(),
			req,
			v.Admin,
			v.Model,
			v.Model.GetObject(),
			&modelBulkActions,
		)

		if err != nil {
			logger.Errorf("failed to call bulk actions embedders: %v", err)
			return nil, except.Fail(
				http.StatusInternalServerError,
				trans.T(req.Context(), "Failed to call bulk actions embedders"),
			)
		}
	}

	var view = &list.View[T]{
		Model:           v.Model.modelObj(),
		ListColumns:     listCols,
		DefaultAmount:   int(amount),
		AllowedMethods:  []string{http.MethodGet, http.MethodPost},
		BaseTemplateKey: v.Admin.Name(),
		TemplateName:    "admin/views/models/list.tmpl",
		AmountParam:     "amount",
		PageParam:       "page",
		Mixins: func(r *http.Request, lv *list.View[T]) []views.View {
			var mixins = make([]views.View, 0)
			if len(modelBulkActions) > 0 {
				mixins = append(mixins, &admin.BulkActionsMixin[T]{
					Admin:       v.Admin,
					BulkActions: modelBulkActions,
					Model:       v.Model.self(),
					RedirectURL: currentURL,
				})
			}

			if v.MixinEmbedders != nil {
				err = v.MixinEmbedders.Call(
					v.Model.GetObject(),
					req,
					v.Admin,
					v.Model,
					v.Model.GetObject(),
					&mixins,
				)

				if err != nil {
					logger.Errorf("failed to call mixins embedders: %v", err)
					except.Fail(
						http.StatusInternalServerError,
						trans.T(req.Context(), "Failed to call mixins embedders"),
					)
					return nil
				}
			}

			if currentURL != "" && permissions.HasObjectPermission(r, v.Model.GetObject(), fmt.Sprintf("%s:export", v.Admin.Name())) {
				mixins = append(mixins, &list.ListExportMixin[T]{
					Model:  v.Model.modelObj(),
					Export: list.ExportText[T],
				})
			}

			return mixins
		},
		QuerySet: func(r *http.Request) *queries.QuerySet[T] {
			return qs
		},
		List: func(r *http.Request, po pagination.PageObject[T], lc []list.ListColumn[T], c ctx.Context) (list.StringRenderer, error) {
			if opts.GetList != nil {
				return opts.GetList(r, v.Admin, v.Model.self(), po.Results())
			}
			return nil, nil
		},
		TitleFieldColumn: func(lc list.ListColumn[T]) list.ListColumn[T] {
			return v.titleFieldColumn(lc, currentURL)
		},
		ChangeContextFn: func(r *http.Request, qs *queries.QuerySet[T], baseCtx ctx.Context) (ctx.Context, error) {
			var paginator = list.PaginatorFromContext[T](r.Context())
			var count, err = paginator.Count()
			if err != nil {
				return nil, err
			}

			buttons := v.headerButtons(r, parent, count, baseCtx)

			if v.HeaderActionsEmbedders != nil {
				err = v.HeaderActionsEmbedders.Call(
					v.Model.GetObject(),
					req,
					v.Admin,
					v.Model,
					v.Model.GetObject(),
					&buttons,
				)

				if err != nil {
					logger.Errorf("failed to call header actions embedders: %v", err)
					except.Fail(
						http.StatusInternalServerError,
						trans.T(req.Context(), "Failed to call header actions embedders"),
					)
					return baseCtx, nil
				}
			}

			var actions = make([]admin.Action, 0)
			if currentURL != "" && permissions.HasObjectPermission(r, v.Model.GetObject(), fmt.Sprintf("%s:export", v.Admin.Name())) {
				query := r.URL.Query()
				query.Set("_export", "1")
				actions = append(actions, admin.Action{
					Icon:  "icon-download",
					Title: trans.T(r.Context(), "Export %s", v.Model.GetPluralLabel(r.Context())),
					URL:   fmt.Sprintf("%s?%s", currentURL, query.Encode()),
				})
			}

			var titleFn func(context.Context) string
			var breadCrumbs []admin.BreadCrumb
			if v.ForChildren {
				titleFn = trans.SP(
					"%s %q (%d child)",
					"%s %q (%d children)",
					count,
					v.Model.GetLabel(r.Context()),
					attrs.ToString(parent),
					count,
				)
				breadCrumbs, err = v.nodeBreadcrumbs(r, parent, false)
				if err != nil {
					return nil, err
				}
			} else {
				titleFn = trans.S(
					"Root %s (%d)",
					v.Model.GetPluralLabel(r.Context()),
					count,
				)
			}

			var context = v.Admin.NewContext(r, baseCtx)
			context.SetPage(admin.PageOptions{
				TitleFn:       titleFn,
				BreadCrumbs:   breadCrumbs,
				HeaderActions: buttons,
				Actions:       actions,
				SidePanels: &menu.SidePanels{
					Panels: []menu.SidePanel{
						admin.SidePanelFilters(
							r, filterForm, list.PageFromContext[T](r.Context()), func(p *menu.BaseSidePanel, r *http.Request) bool {
								return len(opts.Filters) == 0
							},
						),
					},
				},
			})

			context.Set("app", v.Model.App())
			context.Set("model", v.Model.self())
			context.Set("actions", actions)
			if currentURL != "" {
				context.Set("form_action", currentURL)
			}

			var boundBulkActions = admin.BulkActionsFromContext[T](r.Context())
			if boundBulkActions != nil && len(boundBulkActions.Actions) > 0 {
				context.Set("bulk_actions", boundBulkActions.Actions)
			}

			if v.ForChildren {
				context.Set("node", parent)
				context.Set("model_name", v.Model.GetLabel(r.Context()))
				if hasParentNode {
					context.Set("parent_node", parentNode)
				}
			}

			if filterForm != nil {
				context.Set("filter", filterForm)
			}

			return context, nil
		},
	}

	return view, nil
}

func (v TreeNodeListView[T]) currentURL(req *http.Request, parent T) string {
	if v.ForChildren {
		u, impl, err := v.Admin.ModelURL(v.Model.self(), URL_CHILDREN, parent.TreeNodeObject().ID())
		if impl && err == nil {
			return u
		}
		return req.URL.Path
	}

	u, impl, err := v.Admin.ModelURL(v.Model.self(), admin.URL_INDEX)
	if impl && err == nil {
		return u
	}
	return req.URL.Path
}

func (v TreeNodeListView[T]) getListColumns(r *http.Request, currentURL string) ([]list.ListColumn[T], *columns.SortableColumnBuilder[T], error) {
	opts := v.Model.Options.List
	fields := opts.Fields
	if len(fields) == 0 {
		fv := admin.FieldsViewDefaults(opts.FieldsView, v.Model.GetObject(), func(fd attrs.FieldDefinition, _ attrs.Definer) bool {
			switch fd.Name() {
			case "Path", "Depth", "Numchild":
				return false
			}
			rel := fd.Rel()
			if rel == nil {
				return true
			}
			relType := rel.Type()
			return relType == attrs.RelManyToOne || (relType == attrs.RelOneToOne && rel.Through() == nil)
		})
		fields = fv.Fields
	}

	sortBuilder := columns.NewSortableColumnBuilder(v.Model.modelObj())
	cols := make([]list.ListColumn[T], 0, len(fields)+2)
	hasChildrenCol := false
	for i, field := range fields {
		if field == "Children" {
			hasChildrenCol = true
		}
		var col list.ListColumn[T]
		if opts.Columns != nil {
			if c, ok := opts.Columns[field]; ok {
				col = c
			}
		}
		if col == nil && field == "Children" {
			col = v.childrenColumn()
		}
		if col == nil {
			col = v.Model.ListColumn(r.Context(), field)
		}
		cols = append(cols, sortBuilder.AddColumn(col))

		if i == 0 {
			if rowActions := v.rowActions(r, currentURL); len(rowActions) > 0 {
				cols = append(cols, &columns.ListActionsColumn[T]{
					Actions: rowActions,
				})
			}
		}
	}

	if !hasChildrenCol {
		cols = append(cols, sortBuilder.AddColumn(v.childrenColumn()))
	}

	return cols, sortBuilder, nil
}

func (v TreeNodeListView[T]) childrenColumn() list.ListColumn[T] {
	return list.ProcessableFieldColumn[T, int64](
		func(context.Context) string { return "" },
		"Numchild",
		func(r *http.Request, _ attrs.Definitions, row T, _ int64) any {
			node := row.TreeNodeObject()
			if node.Numchild <= 0 {
				return template.HTML("")
			}

			childrenURL, impl, err := v.Admin.ModelURL(v.Model.self(), URL_CHILDREN, node.ID())
			if !impl || err != nil {
				return template.HTML("")
			}

			childrenURL = v.mutateURL(r, childrenURL)

			return template.HTML(fmt.Sprintf(
				`<a href="%s" class="button secondary hollow">%s</a>`,
				template.HTMLEscapeString(childrenURL),
				template.HTMLEscapeString(trans.P(
					r.Context(), "%d child", "%d children",
					int(node.Numchild), node.Numchild,
				)),
			))
		},
	)
}

func (v TreeNodeListView[T]) titleFieldColumn(lc list.ListColumn[T], currentURL string) list.ListColumn[T] {
	col := list.TitleFieldColumn(lc, func(r *http.Request, defs attrs.Definitions, instance T) string {
		primaryField := defs.Primary()
		if primaryField == nil {
			return ""
		}

		pk := primaryField.GetValue()
		if v.Admin.CanModelURL(v.Model.self(), admin.URL_EDIT) {
			if !permissions.HasObjectPermission(r, instance, fmt.Sprintf("%s:edit", v.Admin.Name())) {
				return ""
			}
			if editURL, impl, err := v.Admin.ModelURL(v.Model.self(), admin.URL_EDIT, pk); impl && err == nil {
				if v.ForChildren {
					return addNextURL(editURL, currentURL)
				}
				return editURL
			}
		}

		if childrenURL, impl, err := v.Admin.ModelURL(v.Model.self(), URL_CHILDREN, pk); impl && err == nil {
			return childrenURL
		}

		return ""
	})

	return list.RowSelectColumn(
		"list__row_select",
		nil,
		nil,
		col,
		map[string]any{
			"data-bulk-actions-target": "selectAll",
		},
		map[string]any{
			"data-bulk-actions-target": "checkbox",
		},
	)
}

func (v TreeNodeListView[T]) getQuerySet(r *http.Request, parent T) *queries.QuerySet[T] {
	opts := v.Model.Options.List
	var qs *queries.QuerySet[T]
	if opts.GetQuerySet != nil {
		qs = opts.GetQuerySet(r, v.Admin, v.Model.self(), parent)
	} else if v.ForChildren {
		qs = NewTreeQuerySet(v.Model.modelObj()).WithContext(r.Context()).ChildrenOf(parent).Base()
	} else {
		qs = NewTreeQuerySet(v.Model.modelObj()).WithContext(r.Context()).RootNodes().Base()
	}

	if len(opts.Prefetch.SelectRelated) > 0 {
		qs = qs.SelectRelated(opts.Prefetch.SelectRelated...)
	}
	if len(opts.Prefetch.PrefetchRelated) > 0 {
		qs = qs.Preload(opts.Prefetch.PrefetchRelated...)
	}
	if len(opts.Ordering) > 0 {
		qs = qs.OrderBy(opts.Ordering...)
	} else {
		qs = qs.OrderBy("Path")
	}

	return qs
}

func (v TreeNodeListView[T]) mutateURL(r *http.Request, urlVal string) string {
	newURL := url.URL{Path: urlVal, RawPath: urlVal}

	if v.MutationURLEmbedders != nil {
		err := v.MutationURLEmbedders.Call(
			v.Model.GetObject(),
			r,
			v.Admin,
			v.Model,
			v.Model.GetObject(),
			&newURL,
		)

		if err != nil {
			logger.Errorf("failed to call mutation url embedders: %v", err)
			except.Fail(
				http.StatusInternalServerError,
				trans.T(r.Context(), "Failed to call mutation url embedders"),
			)
			return ""
		}
	}

	return newURL.String()
}

func (v TreeNodeListView[T]) headerButtons(r *http.Request, parent T, count int, baseCtx ctx.Context) []templ.Component {
	var buttons []templ.Component

	if !v.ForChildren {
		if addURL, impl, err := v.Admin.ModelURL(v.Model.self(), admin.URL_ADD); impl && err == nil &&
			permissions.HasObjectPermission(r, v.Model.GetObject(), fmt.Sprintf("%s:add", v.Admin.Name())) {
			newAddUrl := v.mutateURL(r, addURL)
			buttons = append(buttons, components.Link(components.ButtonConfig{
				Text: trans.S("Add Root %s", v.Model.GetLabel(r.Context())),
				Type: components.ClassTypeSecondary,
			}, func() string {
				return addNextURL(newAddUrl, r.URL.String())
			}))
		}
	} else {
		if nodeActions := v.nodeHeaderActions(r, parent); len(nodeActions) > 0 {
			buttons = append(buttons, &menu.Actions{
				Request:   r,
				ClassName: "page-actions lg",
				Actions:   nodeActions,
			})
		}
	}

	boundBulkActions := admin.BulkActionsFromContext[T](r.Context())
	if count > 0 && boundBulkActions != nil &&
		baseCtx.Get("view_list_form") != nil &&
		v.Admin.CanModelURL(v.Model.self(), admin.URL_EDIT) &&
		permissions.HasObjectPermission(r, v.Model.GetObject(), fmt.Sprintf("%s:edit", v.Admin.Name())) {
		buttons = append(buttons, admin.BulkActionButton(
			trans.S("Change"),
			components.ClassTypeWarning|components.ClassTypeHollow,
			"",
			len(boundBulkActions.Actions) > 0,
		))
	}

	if count > 0 && boundBulkActions != nil && len(boundBulkActions.Actions) > 0 {
		for _, action := range boundBulkActions.BulkActions.BulkActions {
			if !action.HasPermission(r, v.Model.self()) {
				continue
			}
			buttons = append(buttons, action.Button())
		}
	}

	return buttons
}

func (v TreeNodeListView[T]) rowActions(r *http.Request, next string) []*columns.ListAction[T] {
	var actions []*columns.ListAction[T]

	if v.Admin.CanModelURL(v.Model.self(), admin.URL_EDIT) {
		editPerm := fmt.Sprintf("%s:edit", v.Admin.Name())
		actions = append(actions, &columns.ListAction[T]{
			Show: func(r *http.Request, defs attrs.Definitions, row T) bool {
				return permissions.HasObjectPermission(r, row, editPerm)
			},
			Text: func(r *http.Request, defs attrs.Definitions, row T) string {
				return trans.T(r.Context(), "Edit")
			},
			URL: func(r *http.Request, defs attrs.Definitions, row T) string {
				primaryField := defs.Primary()
				if primaryField == nil {
					return ""
				}

				u, impl, err := v.Admin.ModelURL(v.Model.self(), admin.URL_EDIT, primaryField.GetValue())
				if !impl || err != nil {
					return ""
				}

				return addNextURL(u, next)
			},
		})
	}

	if v.Admin.CanModelURL(v.Model.self(), URL_ADD_CHILD) {
		addPerm := fmt.Sprintf("%s:add", v.Admin.Name())
		actions = append(actions, &columns.ListAction[T]{
			Show: func(r *http.Request, defs attrs.Definitions, row T) bool {
				return permissions.HasObjectPermission(r, row, addPerm)
			},
			Text: func(r *http.Request, defs attrs.Definitions, row T) string {
				return trans.T(r.Context(), "Add Child")
			},
			URL: func(r *http.Request, defs attrs.Definitions, row T) string {
				primaryField := defs.Primary()
				if primaryField == nil {
					return ""
				}

				u, impl, err := v.Admin.ModelURL(v.Model.self(), URL_ADD_CHILD, primaryField.GetValue())
				if !impl || err != nil {
					return ""
				}

				u = v.mutateURL(r, u)
				return addNextURL(u, next)
			},
		})
	}

	if v.Admin.CanModelURL(v.Model.self(), URL_MOVE) {
		movePerm := fmt.Sprintf("%s:move", v.Admin.Name())
		actions = append(actions, &columns.ListAction[T]{
			Show: func(r *http.Request, defs attrs.Definitions, row T) bool {
				return !row.TreeNodeObject().IsRoot() && permissions.HasObjectPermission(r, row, movePerm)
			},
			Text: func(r *http.Request, defs attrs.Definitions, row T) string {
				return trans.T(r.Context(), "Move")
			},
			URL: func(r *http.Request, defs attrs.Definitions, row T) string {
				primaryField := defs.Primary()
				if primaryField == nil {
					return ""
				}

				u, impl, err := v.Admin.ModelURL(v.Model.self(), URL_MOVE, primaryField.GetValue())
				if !impl || err != nil {
					return ""
				}

				return addNextURL(u, next)
			},
		})
	}

	if v.Admin.CanModelURL(v.Model.self(), admin.URL_DELETE) {
		delPerm := fmt.Sprintf("%s:delete", v.Admin.Name())
		actions = append(actions, &columns.ListAction[T]{
			Show: func(r *http.Request, defs attrs.Definitions, row T) bool {
				return permissions.HasObjectPermission(r, row, delPerm)
			},
			Text: func(r *http.Request, defs attrs.Definitions, row T) string {
				return trans.T(r.Context(), "Delete")
			},
			URL: func(r *http.Request, defs attrs.Definitions, row T) string {
				primaryField := defs.Primary()
				if primaryField == nil {
					return ""
				}

				u, impl, err := v.Admin.ModelURL(v.Model.self(), admin.URL_DELETE, primaryField.GetValue())
				if !impl || err != nil {
					return ""
				}

				return addNextURL(u, next)
			},
		})
	}

	if v.Model.Options.List.RowActions != nil {
		actions = append(actions, v.Model.Options.List.RowActions(r, next)...)
	}

	return actions
}

func (v TreeNodeListView[T]) nodeHeaderActions(r *http.Request, node T) []menu.Action {
	var actions []menu.Action
	pk := node.TreeNodeObject().ID()

	if editURL, impl, err := v.Admin.ModelURL(v.Model.self(), admin.URL_EDIT, pk); impl && err == nil {
		editPerm := fmt.Sprintf("%s:edit", v.Admin.Name())
		actions = append(actions, &menu.BaseAction{
			Text: trans.S("Edit"),
			Show: func(r *http.Request) bool {
				return permissions.HasObjectPermission(r, node, editPerm)
			},
			URL: func(r *http.Request) string {
				return editURL
			},
		})
	}

	if addChildURL, impl, err := v.Admin.ModelURL(v.Model.self(), URL_ADD_CHILD, pk); impl && err == nil {
		addPerm := fmt.Sprintf("%s:add", v.Admin.Name())
		addChildURL = v.mutateURL(r, addChildURL)
		actions = append(actions, &menu.BaseAction{
			Text: trans.S("Add Child"),
			Show: func(r *http.Request) bool {
				return permissions.HasObjectPermission(r, node, addPerm)
			},
			URL: func(r *http.Request) string {
				return addChildURL
			},
		})
	}

	if !node.TreeNodeObject().IsRoot() {
		if moveURL, impl, err := v.Admin.ModelURL(v.Model.self(), URL_MOVE, pk); impl && err == nil {
			movePerm := fmt.Sprintf("%s:move", v.Admin.Name())
			actions = append(actions, &menu.BaseAction{
				Text: trans.S("Move"),
				Show: func(r *http.Request) bool {
					return permissions.HasObjectPermission(r, node, movePerm)
				},
				URL: func(r *http.Request) string {
					return moveURL
				},
			})
		}
	}

	if deleteURL, impl, err := v.Admin.ModelURL(v.Model.self(), admin.URL_DELETE, pk); impl && err == nil {
		delPerm := fmt.Sprintf("%s:delete", v.Admin.Name())
		actions = append(actions, &menu.BaseAction{
			Text: trans.S("Delete"),
			Show: func(r *http.Request) bool {
				return permissions.HasObjectPermission(r, node, delPerm)
			},
			URL: func(r *http.Request) string {
				return deleteURL
			},
		})
	}

	if v.Model.Options.List.NodeHeaderActions != nil {
		actions = append(actions, v.Model.Options.List.NodeHeaderActions(r, node)...)
	}

	return actions
}

func (v TreeNodeListView[T]) nodeBreadcrumbs(r *http.Request, node T, urlForLast bool) ([]admin.BreadCrumb, error) {
	tn := node.TreeNodeObject()
	breadcrumbs := make([]admin.BreadCrumb, 0, tn.Depth+2)

	rootCrumb := admin.BreadCrumb{
		Title: trans.T(r.Context(), "Root %s", v.Model.GetPluralLabel(r.Context())),
	}
	if rootURL, impl, err := v.Admin.ModelURL(v.Model.self(), admin.URL_INDEX); err == nil && impl {
		rootURL = v.mutateURL(r, rootURL)
		rootCrumb.URL = rootURL
	}

	breadcrumbs = append(breadcrumbs, rootCrumb)

	if tn.Depth > 0 {
		ancestors, err := NewTreeQuerySet(v.Model.modelObj()).
			WithContext(r.Context()).
			GetAncestors(tn.Path, tn.Depth)
		if err != nil {
			return nil, err
		}

		slices.SortStableFunc(ancestors, func(a, b T) int {
			da := a.TreeNodeObject().Depth
			db := b.TreeNodeObject().Depth
			if da < db {
				return -1
			}
			if da > db {
				return 1
			}
			return 0
		})

		for _, anc := range ancestors {
			ancURL, impl, err := v.Admin.ModelURL(v.Model.self(), URL_CHILDREN, anc.TreeNodeObject().ID())
			if err != nil || !impl {
				ancURL = ""
			}

			if ancURL != "" {
				ancURL = v.mutateURL(r, ancURL)
			}

			breadcrumbs = append(breadcrumbs, admin.BreadCrumb{
				Title: attrs.ToString(anc),
				URL:   ancURL,
			})
		}
	}

	last := admin.BreadCrumb{
		Title: attrs.ToString(node),
	}

	if urlForLast && !attrs.IsZero(tn.ID()) {
		if nodeURL, impl, err := v.Admin.ModelURL(v.Model.self(), URL_CHILDREN, tn.ID()); err == nil && impl {
			nodeURL = v.mutateURL(r, nodeURL)
			last.URL = nodeURL
		}
	}

	breadcrumbs = append(breadcrumbs, last)

	return breadcrumbs, nil
}

func addNextURL(current, next string) string {
	if next == "" || current == "" {
		return current
	}
	var rawQuery string
	var parts = strings.SplitN(current, "?", 2)
	if len(parts) > 1 {
		rawQuery = parts[1]
	}

	u := url.URL{RawPath: parts[0], Path: parts[0], RawQuery: rawQuery}
	q := u.Query()
	q.Set("next", next)
	u.RawQuery = q.Encode()
	return u.String()
}
