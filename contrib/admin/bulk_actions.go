package admin

import (
	"fmt"
	"net/http"
	"net/url"

	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/messages"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/a-h/templ"
)

type BulkAction[T attrs.Definer] interface {
	Order() int
	Name() string
	Button() templ.Component
	HasPermission(r *http.Request, model Model) bool
	Execute(w http.ResponseWriter, r *http.Request, model Model, qs *queries.QuerySet[T]) (int, error)
}

type BulkActionsMixin[T attrs.Definer] struct {
	Admin       *Admin
	BulkActions []BulkAction[T]
	Model       Model
	RedirectURL string
}

func (m BulkActionsMixin[T]) ServeXXX(w http.ResponseWriter, r *http.Request) {}

func (b *BulkActionsMixin[T]) Bind(w http.ResponseWriter, req *http.Request, view views.View) (http.ResponseWriter, *http.Request, views.View) {
	adminSite := b.Admin
	if adminSite == nil {
		adminSite = AdminFromContext(req.Context())
	}

	var actions = make(map[string]BulkAction[T])
	var hasBulkActionsPerm = adminSite != nil && permissions.HasPermission(req, fmt.Sprintf("%s:bulk_actions", adminSite.name))
	if hasBulkActionsPerm {
		for _, action := range b.BulkActions {
			if !action.HasPermission(req, b.Model) {
				continue
			}

			actions[action.Name()] = action
		}
	}

	bound := &BoundBulkActionsMixin[T]{
		Admin:       adminSite,
		BulkActions: b,
		Actions:     actions,
	}

	var nextCtx = contextWith(req.Context(), contextKeyBulkActions, bound)
	if len(actions) > 0 {
		nextCtx = list.SetAllowListRowSelect(nextCtx, true)
	}
	req = req.WithContext(nextCtx)

	return w, req, bound
}

type BoundBulkActionsMixin[T attrs.Definer] struct {
	Admin       *Admin
	BulkActions *BulkActionsMixin[T]
	Actions     map[string]BulkAction[T]
}

func (m BoundBulkActionsMixin[T]) ServeXXX(w http.ResponseWriter, r *http.Request) {}
func (m BoundBulkActionsMixin[T]) Hijack(w http.ResponseWriter, r *http.Request, view views.View, qs *queries.QuerySet[T], viewCtx ctx.Context) (http.ResponseWriter, *http.Request, error) {
	if len(m.Actions) == 0 {
		return w, r, nil
	}

	r = r.WithContext(list.SetAllowListRowSelect(r.Context(), true))

	if r.Method == http.MethodPost {
		r.ParseForm()

		var listSelected = r.PostForm["list__row_select"]
		var actionName = r.PostFormValue("list_action")

		if len(listSelected) > 0 {
			var meta = attrs.GetModelMeta(m.BulkActions.Model.GetObject())
			var defs = meta.Definitions()
			var primaryField = defs.Primary()

			qs = qs.Filter(
				fmt.Sprintf("%s__in", primaryField.Name()),
				listSelected,
			)
		}

		// if there is no action passed; we assume update view
		if actionName == "" {
			goto continueView
		}

		var action, ok = m.Actions[actionName]
		if !ok {
			return nil, nil, except.Fail(
				http.StatusBadRequest,
				trans.T(r.Context(), "Invalid list action"),
			)
		}

		var model = m.BulkActions.Model
		var changed, err = action.Execute(w, r, model, qs)
		if err != nil {
			logger.Errorf(
				"Failed to execute bulk action %s: %v",
				action.Name(), err,
			)
			return nil, nil, except.Fail(
				http.StatusInternalServerError,
				trans.T(r.Context(), "Failed to apply list action"),
			)
		}

		var adminSite = m.Admin
		if adminSite == nil {
			adminSite = AdminFromContext(r.Context())
		}

		var redirectURL = r.URL.Path
		if m.BulkActions.RedirectURL != "" {
			redirectURL = m.BulkActions.RedirectURL
		} else if adminSite != nil {
			if indexUrl, impl, err := adminSite.ModelURL(model.GetObject(), URL_INDEX); impl && err == nil {
				redirectURL = indexUrl
			}
		}

		switch {
		case changed == 1:
			messages.Success(r, trans.T(r.Context(), "List action applied successfully to one object"))
			http.Redirect(w, r, redirectURL, http.StatusSeeOther)
		case changed > 1:
			messages.Success(r, trans.T(r.Context(), "List action applied successfully to multiple objects"))
			http.Redirect(w, r, redirectURL, http.StatusSeeOther)
		}

		return nil, nil, nil
	}

continueView:
	return w, r, nil
}

type BaseBulkAction[T attrs.Definer] struct {
	ID            string
	Btn           templ.Component
	Ordering      int
	Permissions   []string
	PermissionsFn func(r *http.Request, model Model) bool
	Func          func(w http.ResponseWriter, r *http.Request, model Model, qs *queries.QuerySet[T]) (int, error)
}

func (b *BaseBulkAction[T]) Order() int {
	return b.Ordering
}

func (b *BaseBulkAction[T]) Name() string {
	return b.ID
}

func (b *BaseBulkAction[T]) Button() templ.Component {
	return b.Btn
}

func (b *BaseBulkAction[T]) HasPermission(r *http.Request, model Model) bool {
	if b.PermissionsFn != nil && !b.PermissionsFn(r, model) {
		return false
	}
	if len(b.Permissions) == 0 {
		return true
	}
	return permissions.HasPermission(r, b.Permissions...)
}

func (b *BaseBulkAction[T]) Execute(w http.ResponseWriter, r *http.Request, model Model, qs *queries.QuerySet[T]) (int, error) {
	return b.Func(w, r, model, qs)
}

func BulkActionDelete[T attrs.Definer]() BulkAction[T] {
	return &BaseBulkAction[T]{
		ID:       "delete",
		Ordering: 100,
		Btn:      BulkActionButton(trans.S("Delete"), components.ClassTypeDanger, "delete", true),
		PermissionsFn: func(r *http.Request, model Model) bool {
			if !model.CanBuildModelURL(model.GetObject(), URL_BULK_DELETE) {
				return false
			}
			adminSite := AdminFromContext(r.Context())
			return adminSite != nil && permissions.HasPermission(r, fmt.Sprintf("%s:delete", adminSite.Name()))
		},
		Func: func(w http.ResponseWriter, r *http.Request, model Model, qs *queries.QuerySet[T]) (int, error) {
			adminSite := AdminFromContext(r.Context())
			if adminSite == nil {
				return 0, fmt.Errorf("missing admin site in context")
			}

			bulkDeleteURL, impl, err := adminSite.ModelURL(model.GetObject(), URL_BULK_DELETE)
			if !impl || err != nil {
				return 0, fmt.Errorf("failed to reverse bulk_delete URL for %s: %w", model.GetName(), err)
			}

			primary := attrs.GetModelMeta(model.GetObject()).Definitions().Primary()
			rowCnt, rowIter, err := qs.Select(primary.Name()).IterAll()
			if err != nil {
				return 0, err
			}

			values := make([]string, 0, rowCnt)
			for row, err := range rowIter {
				if err != nil {
					return 0, err
				}
				val, err := attrs.Define(qs.Context(), row.Object).Primary().Value()
				if err != nil {
					return 0, err
				}
				values = append(values, attrs.ToString(val))
			}

			q := url.Values{
				"pk_list": values,
				"_next":    []string{r.URL.RequestURI()},
			}
			http.Redirect(w, r, fmt.Sprintf("%s?%s", bulkDeleteURL, q.Encode()), http.StatusSeeOther)
			return 0, nil
		},
	}
}

func BulkActionButton(text any, typ components.ClassType, actionName string, requiresSelected bool) templ.Component {

	var attrs = map[string]any{
		"type":  "submit",
		"name":  "list_action",
		"value": actionName,
	}

	if requiresSelected {
		attrs["data-bulk-actions-target"] = "execute"
	}

	return components.Button(components.ButtonConfig{
		Text:  trans.GetTextFunc(text),
		Type:  typ,
		Attrs: attrs,
	})
}
