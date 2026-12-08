package admin

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"reflect"

	"github.com/Nigel2392/go-django/contrib/messages"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2"
)

const defaultDeleteTemplate = "admin/views/models/delete.tmpl"

var (
	_ views.BindableView  = (*AdminDeleteView[attrs.Definer])(nil)
	_ views.BindableView  = AdminDeleteView[attrs.Definer]{}
	_ views.ErrorHandler  = (*AdminDeleteView[attrs.Definer])(nil)
	_ DeleteView          = (*AdminDeleteView[attrs.Definer])(nil)
	_ views.SetupView     = (*boundDeleteView[attrs.Definer])(nil)
	_ views.ContextGetter = (*boundDeleteView[attrs.Definer])(nil)
)

type AdminDeleteView[T attrs.Definer] struct {
	BaseAdminView[DeleteableModel[T]]

	// TemplateName overrides the default delete confirmation template.
	TemplateName string

	// GetInstance loads the model instance to delete for the route ID.
	// When nil, v.Model.GetInstance(r.Context(), id) is used.
	GetInstance func(r *http.Request, adminSite *Admin, model DeleteableModel[T], id string) (T, error)

	// GetHandler overrides the entire delete view after permission checks succeed.
	GetHandler func(r *http.Request, instances []T) views.View

	// DeleteInstances deletes the resolved model instances on POST.
	// When nil, queries.GetQuerySetWithContext(...).Delete(...) is used.
	DeleteInstances func(ctx context.Context, instances []T) error
}

func (v AdminDeleteView[T]) ServeXXX(w http.ResponseWriter, req *http.Request) {}

func (v AdminDeleteView[T]) Bind(_ http.ResponseWriter, r *http.Request) (views.View, error) {
	adminSite := v.Admin
	if adminSite == nil {
		adminSite = AdminFromContext(r.Context())
	}
	if adminSite == nil || isNilValue(v.Model) {
		return nil, except.RaiseInternalServerError("Delete view is missing Admin or Model")
	}

	// Default to delete permission and wrap Bind errors with denyOrErr so unauthorized callers are redirected instead of probing object existence.
	perms := v.Permissions
	if len(perms) == 0 {
		perms = []string{fmt.Sprintf("%s:delete", adminSite.name)}
	}
	denyOrErr := func(err error) (views.View, error) {
		if !permissions.HasObjectPermission(r, v.Model.GetObject(), perms...) {
			return &deniedRedirectView{admin: adminSite}, nil
		}
		return nil, err
	}

	id := mux.Vars(r).Get("model_id")
	if id == "" {
		return denyOrErr(except.RaiseBadRequest(
			trans.T(r.Context(), "Model ID is required"),
		))
	}

	var (
		instance T
		err      error
	)
	if v.GetInstance != nil {
		instance, err = v.GetInstance(r, adminSite, v.Model, id)
	} else {
		instance, err = v.Model.GetInstance(r.Context(), id)
	}
	if err != nil {
		if errors.Is(err, errors.NoRows) || errors.Is(err, sql.ErrNoRows) {
			return denyOrErr(except.RaiseNotFound(
				trans.T(r.Context(), "%s not found", v.Model.GetLabel(r.Context())),
			))
		}
		if errors.Is(err, errors.ValueError) || errors.Is(err, errors.FieldNull) {
			return denyOrErr(except.RaiseBadRequest(
				trans.T(r.Context(), "Invalid model ID"),
			))
		}
		return denyOrErr(fmt.Errorf("failed to get instance: %w", err))
	}
	if isNilValue(instance) {
		return denyOrErr(except.RaiseNotFound(
			trans.T(r.Context(), "%s not found", v.Model.GetLabel(r.Context())),
		))
	}

	bound := newBoundDeleteView(
		adminSite,
		v.Model,
		v.TemplateName,
		perms,
		[]T{instance},
		v.DeleteInstances,
	)
	bound.getHandler = v.GetHandler
	return bound, nil
}

type boundDeleteView[T attrs.Definer] struct {
	views.BaseView
	Admin           *Admin
	Model           Model
	Permissions     []string
	Instances       []T
	DeleteInstances func(ctx context.Context, instances []T) error
	getHandler      func(r *http.Request, instances []T) views.View
}

func newBoundDeleteView[T attrs.Definer](
	adminSite *Admin,
	model Model,
	templateName string,
	perms []string,
	instances []T,
	deleteInstances func(ctx context.Context, instances []T) error,
) *boundDeleteView[T] {
	if templateName == "" {
		templateName = defaultDeleteTemplate
	}
	return &boundDeleteView[T]{
		BaseView: views.BaseView{
			AllowedMethods:  []string{http.MethodGet, http.MethodPost},
			BaseTemplateKey: adminSite.name,
			TemplateName:    templateName,
		},
		Admin:           adminSite,
		Model:           model,
		Permissions:     perms,
		Instances:       instances,
		DeleteInstances: deleteInstances,
	}
}

func (v *boundDeleteView[T]) primaryField() attrs.FieldDefinition {
	var meta = attrs.GetModelMeta(v.Model.GetObject())
	var defs = meta.Definitions()
	return defs.Primary()
}

func (v *boundDeleteView[T]) pkList(c context.Context) []any {
	var pks = make([]any, len(v.Instances))
	for i, instance := range v.Instances {
		pks[i] = attrs.PrimaryKey(c, instance)
	}
	return pks
}

func (v *boundDeleteView[T]) Setup(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
	if len(v.Instances) == 0 {
		except.Fail(
			http.StatusNotFound,
			trans.T(r.Context(), "No instances found to delete"),
		)
		return nil, nil
	}

	perms := v.Permissions
	if len(perms) == 0 {
		perms = []string{fmt.Sprintf("%s:delete", v.Admin.name)}
	}

	for _, instance := range v.Instances {
		if !permissions.HasObjectPermission(r, instance, perms...) {
			v.Admin.Redirects.Login(w, r, r.URL.Path)
			return nil, nil
		}
	}

	if v.getHandler != nil {
		views.Serve(v.getHandler(r, v.Instances)).ServeHTTP(w, r)
		return nil, nil
	}

	return w, r
}

func (v *boundDeleteView[T]) GetContext(req *http.Request) (ctx.Context, error) {
	c := v.Admin.NewContext(req, nil)
	c.Set("app", v.Model.App())
	c.Set("model", v.Model)
	c.Set("instances", v.Instances)
	c.Set("pk_list", v.pkList(req.Context()))

	if len(v.Instances) == 1 {
		c.Set("instance", v.Instances[0])
		c.Set("primaryField", v.primaryField())
	}

	c.SetPage(PageOptions{
		TitleFn: func(ctx context.Context) string {
			if len(v.Instances) == 1 {
				return trans.T(ctx, "Delete %s", v.Model.GetLabel(ctx))
			}
			return trans.T(ctx, "Delete %d %s", len(v.Instances), v.Model.GetPluralLabel(ctx))
		},
	})

	if next := req.FormValue("_next"); next != "" {
		c.Set("BackURL", next)
	}

	return c, nil
}

func (v *boundDeleteView[T]) ServePOST(w http.ResponseWriter, r *http.Request) {
	var definerInstances = make([]attrs.Definer, len(v.Instances))
	for i, instance := range v.Instances {
		definerInstances[i] = instance
	}
	for hook := range HOOK_MODEL_DELETE.Iter {
		hook(v.Admin, r, v.Model, definerInstances)
	}

	var err error
	if v.DeleteInstances != nil {
		err = v.DeleteInstances(r.Context(), v.Instances)
	} else {
		var deleted int64
		deleted, err = queries.GetQuerySetWithContext(r.Context(), v.Model.GetObject().(T)).Delete(v.Instances...)
		assert.False(
			err == nil && deleted == 0,
			trans.T(r.Context(),
				"model %T not deleted, model does not implement models.Deleter interface", v.Instances[0],
			),
		)
	}

	var pks any
	var pkList = v.pkList(r.Context())
	if len(pkList) == 1 {
		pks = pkList[0]
	} else {
		pks = pkList
	}

	if err != nil {
		messages.Error(r,
			trans.T(r.Context(),
				"Failed to delete %s (%v): %v",
				v.Model.GetLabel(r.Context()),
				pks,
				err,
			),
		)
	} else {
		messages.Warning(r,
			trans.T(r.Context(),
				"Successfully deleted %s (%v)",
				v.Model.GetLabel(r.Context()),
				pks,
			),
		)
	}

	if nextURL := r.FormValue("_next"); nextURL != "" {
		http.Redirect(w, r, nextURL, http.StatusSeeOther)
		return
	}

	if listViewURL, impl, err := v.Admin.ModelURL(v.Model.GetObject(), URL_INDEX); impl && err == nil {
		http.Redirect(w, r, listViewURL, http.StatusSeeOther)
		return
	}

	v.Admin.Redirects.Home(w, r)
}

func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	return rv.Kind() == reflect.Ptr && rv.IsNil()
}
