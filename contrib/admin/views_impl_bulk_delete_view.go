package admin

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	"github.com/Nigel2392/go-django/contrib/admin/searches"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views"
)

var (
	_ views.BindableView = (*AdminBulkDeleteView[attrs.Definer])(nil)
	_ views.BindableView = AdminBulkDeleteView[attrs.Definer]{}
	_ views.ErrorHandler = (*AdminBulkDeleteView[attrs.Definer])(nil)
	_ BulkDeleteView     = (*AdminBulkDeleteView[attrs.Definer])(nil)
)

type AdminBulkDeleteView[T attrs.Definer] struct {
	BaseAdminView[BulkDeleteableModel]

	// TemplateName overrides the default delete confirmation template.
	TemplateName string

	// GetQuerySet returns the queryset used to load the instances selected for bulk deletion.
	// When nil, queries.GetQuerySetWithContext(r.Context(), v.Model.GetObject().(T)) is used.
	GetQuerySet func(r *http.Request, adminSite *Admin, model Model) *queries.QuerySet[T]

	// Prefetch defines optional SelectRelated and PrefetchRelated relations to load.
	Prefetch searches.Prefetch

	// GetHandler overrides the entire bulk delete view after permission checks succeed.
	GetHandler func(r *http.Request, instances []T) views.View

	// DeleteInstances deletes the resolved model instances on POST.
	// When nil, queries.GetQuerySetWithContext(...).Delete(...) is used.
	DeleteInstances func(ctx context.Context, instances []T) error
}

func (v AdminBulkDeleteView[T]) ServeXXX(w http.ResponseWriter, req *http.Request) {}

func (v AdminBulkDeleteView[T]) Bind(_ http.ResponseWriter, r *http.Request) (views.View, error) {
	adminSite := v.Admin
	if adminSite == nil {
		adminSite = AdminFromContext(r.Context())
	}
	if adminSite == nil || isNilValue(v.Model) {
		return nil, except.RaiseInternalServerError("Bulk delete view is missing Admin or Model")
	}

	// Default to bulk_actions and delete permissions and wrap Bind errors with denyOrErr so unauthorized callers are redirected instead of probing records.
	perms := v.Permissions
	if len(perms) == 0 {
		perms = []string{
			adminSite.Permission(PERM_BULK_ACTIONS),
			adminSite.Permission(PERM_DELETE),
		}
	}
	denyOrErr := func(err error) (views.View, error) {
		if !permissions.HasObjectPermission(r, v.Model.GetObject(), perms...) {
			return &deniedRedirectView{admin: adminSite}, nil
		}
		return nil, err
	}

	rawPKs := r.URL.Query()["pk_list"]
	pkList := make([]string, 0, len(rawPKs))
	for _, pk := range rawPKs {
		if pk != "" {
			pkList = append(pkList, pk)
		}
	}
	if len(pkList) == 0 {
		return denyOrErr(except.RaiseBadRequest(
			trans.T(r.Context(), "No primary keys provided for bulk delete"),
		))
	}

	primary := attrs.GetModelMeta(v.Model.GetObject()).Primary()
	if primary == nil {
		return nil, except.RaiseInternalServerError(
			trans.T(r.Context(), "Model %s has no primary key field", v.Model.GetLabel(r.Context())),
		)
	}

	parsedPKs, err := queries.ParsePrimaryKeys(v.Model.GetObject(), pkList)
	if err != nil {
		return denyOrErr(except.RaiseBadRequest(
			trans.T(r.Context(), "Invalid primary key in bulk delete"),
		))
	}

	qs := v.getQuerySet(r, adminSite)
	rows, err := qs.
		Filter(fmt.Sprintf("%s__in", primary.Name()), parsedPKs).
		All()
	if err != nil {
		if except.GetServerError(err) != nil {
			return denyOrErr(err)
		}
		if errors.Is(err, errors.ValueError) || errors.Is(err, errors.FieldNull) {
			return denyOrErr(except.RaiseBadRequest(
				trans.T(r.Context(), "Invalid primary key in bulk delete"),
			))
		}
		return denyOrErr(fmt.Errorf("failed to retrieve instances for bulk delete: %w", err))
	}

	instances := slices.Collect(rows.Objects())
	if len(instances) == 0 {
		return denyOrErr(except.RaiseNotFound(
			trans.T(r.Context(), "No %s found for bulk delete", v.Model.GetPluralLabel(r.Context())),
		))
	}

	bound := newBoundDeleteView(
		adminSite,
		v.Model,
		v.TemplateName,
		perms,
		instances,
		v.DeleteInstances,
	)
	bound.getHandler = v.GetHandler
	return bound, nil
}

func (v AdminBulkDeleteView[T]) getQuerySet(r *http.Request, adminSite *Admin) *queries.QuerySet[T] {
	var qs *queries.QuerySet[T]
	if v.GetQuerySet != nil {
		qs = v.GetQuerySet(r, adminSite, v.Model)
	} else {
		qs = queries.GetQuerySetWithContext(r.Context(), v.Model.GetObject().(T))
	}
	if len(v.Prefetch.SelectRelated) > 0 {
		qs = qs.SelectRelated(v.Prefetch.SelectRelated...)
	}
	if len(v.Prefetch.PrefetchRelated) > 0 {
		qs = qs.Preload(v.Prefetch.PrefetchRelated...)
	}
	return qs
}
