package treenode

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components/columns"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/Nigel2392/versatile/embedders"
)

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
	q.Set("_next", next)
	u.RawQuery = q.Encode()
	return u.String()
}

type BaseTreeNodeView[T Model] struct {
	Admin                  *admin.Admin
	Model                  *TreeNodeModel[T]
	MutationURLEmbedders   *embedders.MethodRegistry[admin.View_List_MutationURLEmbeddersFunc[T]]
	BulkActionsEmbedders   *embedders.MethodRegistry[admin.View_List_BulkActionsEmbeddersFunc[T]]
	MixinEmbedders         *embedders.MethodRegistry[admin.View_List_MixinEmbeddersFunc[T]]
	HeaderActionsEmbedders *embedders.MethodRegistry[admin.View_List_HeaderActionsEmbeddersFunc[T]]
}

func (v BaseTreeNodeView[T]) currentURL(req *http.Request) string {
	u, impl, err := v.Admin.ModelURL(v.Model.self(), admin.URL_INDEX)
	if impl && err == nil {
		return u
	}
	return req.URL.Path
}

func (v BaseTreeNodeView[T]) embedderTarget(r *http.Request) T {
	if parent, ok := treeParentFromContext[T](r.Context()); ok {
		return parent
	}
	return v.Model.GetObject().(T)
}

func (v BaseTreeNodeView[T]) mixinsForView(r *http.Request, lv *list.View[T], currentURL string) []views.View {
	var target = v.embedderTarget(r)
	var modelBulkActions = v.Model.Options.List.BulkActions
	if v.BulkActionsEmbedders != nil {
		err := v.BulkActionsEmbedders.Call(
			target,
			r,
			v.Admin,
			v.Model,
			target,
			&modelBulkActions,
		)

		if err != nil {
			logger.Errorf("failed to call bulk actions embedders: %v", err)
			except.Fail(
				http.StatusInternalServerError,
				trans.T(r.Context(), "Failed to call bulk actions embedders"),
			)
			return nil
		}
	}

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
		err := v.MixinEmbedders.Call(
			target,
			r,
			v.Admin,
			v.Model,
			target,
			&mixins,
		)

		if err != nil {
			logger.Errorf("failed to call mixins embedders: %v", err)
			except.Fail(
				http.StatusInternalServerError,
				trans.T(r.Context(), "Failed to call mixins embedders"),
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
}

func (v BaseTreeNodeView[T]) getListColumns(r *http.Request, currentURL string) ([]list.ListColumn[T], *columns.SortableColumnBuilder[T], error) {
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

func (v BaseTreeNodeView[T]) childrenColumn() list.ListColumn[T] {
	return list.ProcessableFieldColumn(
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

func (v BaseTreeNodeView[T]) titleFieldColumn(lc list.ListColumn[T], currentURL string) list.ListColumn[T] {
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
				return addNextURL(v.mutateURL(r, editURL), currentURL)
			}
		}

		if childrenURL, impl, err := v.Admin.ModelURL(v.Model.self(), URL_CHILDREN, pk); impl && err == nil {
			return v.mutateURL(r, childrenURL)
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

func (v BaseTreeNodeView[T]) mutateURL(r *http.Request, urlVal string) string {
	newURL := url.URL{Path: urlVal, RawPath: urlVal}

	if v.MutationURLEmbedders != nil {
		target := v.embedderTarget(r)
		err := v.MutationURLEmbedders.Call(
			target,
			r,
			v.Admin,
			v.Model,
			target,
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

func (v BaseTreeNodeView[T]) rowActions(r *http.Request, next string) []*columns.ListAction[T] {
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

func (v BaseTreeNodeView[T]) nodeHeaderActions(r *http.Request, node T) []menu.Action {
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
