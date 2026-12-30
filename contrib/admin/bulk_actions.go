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
	// Check model-scoped bulk_actions permission via PermissionTester when a model is attached so per-model permission rules are enforced.
	var hasBulkActionsPerm bool
	if adminSite != nil {
		if b.Model != nil {
			hasBulkActionsPerm = b.Model.PermissionTester().HasPermission(req, PERM_BULK_ACTIONS)
		} else {
			hasBulkActionsPerm = permissions.HasPermission(req, adminSite.Permission(PERM_BULK_ACTIONS))
		}
	}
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
	// Only enable row selection checkboxes when the user has at least one permitted bulk action.
	if len(m.Actions) > 0 {
		r = r.WithContext(list.SetAllowListRowSelect(r.Context(), true))
	}

	if r.Method == http.MethodPost {
		r.ParseForm()

		var actionName = r.PostFormValue("list_action")

		// if there is no action passed; we assume update view
		if actionName == "" {
			goto continueView
		}

		// Return 403 Forbidden when a POST submits a bulk action without any permitted actions rather than silently bypassing it.
		if len(m.Actions) == 0 {
			return nil, nil, except.Fail(
				http.StatusForbidden,
				trans.T(r.Context(), "Permission denied"),
			)
		}

		var action, ok = m.Actions[actionName]
		if !ok {
			return nil, nil, except.Fail(
				http.StatusBadRequest,
				trans.T(r.Context(), "Invalid list action"),
			)
		}

		// Filter the queryset by selected primary keys only after validating bulk action permissions so unauthorized requests cannot alter the view queryset.
		var listSelected = r.PostForm["list__row_select"]
		if len(listSelected) > 0 {
			var obj = m.BulkActions.Model.GetObject()
			var primaryField = attrs.GetModelMeta(obj).Primary()
			var parsedPKs, err = queries.ParsePrimaryKeys(obj, listSelected)
			if err != nil {
				return nil, nil, except.Fail(
					http.StatusBadRequest,
					trans.T(r.Context(), "Invalid primary key"),
				)
			}

			qs = qs.Filter(
				fmt.Sprintf("%s__in", primaryField.Name()),
				parsedPKs,
			)
		}

		var model = m.BulkActions.Model
		var changed, err = action.Execute(w, r, model, qs)
		if err != nil {
			logger.Errorf(r.Context(),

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
	// Delegate bulk action permission checks to the target model's PermissionTester when present so model-scoped rules are respected.
	if model != nil {
		return model.PermissionTester().HasPermission(r, b.Permissions...)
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
			// Require model-scoped delete permission via PermissionTester so users cannot invoke bulk delete on models they cannot delete.
			return adminSite != nil && model.PermissionTester().HasPermission(r, PERM_DELETE)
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
				"_next":   []string{r.URL.RequestURI()},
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
