package admin2

import (
	"fmt"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/messages"
	queries "github.com/Nigel2392/go-django/queries/src"
	django "github.com/Nigel2392/go-django/src"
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
	BulkActions []BulkAction[T]
	Model       Model
}

func (m BulkActionsMixin[T]) ServeXXX(w http.ResponseWriter, r *http.Request) {}

func (b *BulkActionsMixin[T]) Bind(w http.ResponseWriter, req *http.Request, view views.View) (http.ResponseWriter, *http.Request, views.View) {
	var actions = make(map[string]BulkAction[T])
	var hasBulkActionsPerm = permissions.HasPermission(req, "admin:bulk_actions")
	if hasBulkActionsPerm {
		for _, action := range b.BulkActions {
			if !action.HasPermission(req, b.Model) {
				continue
			}

			actions[action.Name()] = action
		}
	}

	bound := &BoundBulkActionsMixin[T]{
		BulkActions: b,
		Actions:     actions,
	}

	req = req.WithContext(contextWith(
		req.Context(), contextKeyBulkActions, bound,
	))

	return w, req, bound
}

type BoundBulkActionsMixin[T attrs.Definer] struct {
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

		switch {
		case changed == 1:
			messages.Success(r, trans.T(r.Context(), "List action applied successfully to one object"))
			http.Redirect(w, r, django.Reverse("admin:apps:model", model.App().GetName(), model.GetName()), http.StatusSeeOther)
		case changed > 1:
			messages.Success(r, trans.T(r.Context(), "List action applied successfully to multiple objects"))
			http.Redirect(w, r, django.Reverse("admin:apps:model", model.App().GetName(), model.GetName()), http.StatusSeeOther)
		}

		return nil, nil, nil
	}

continueView:
	return w, r, nil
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
