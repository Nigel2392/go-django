package orders

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"

	"github.com/Nigel2392/go-django/contrib/shop/models/orders/capabilities"
	"github.com/Nigel2392/go-django/contrib/translations"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
)

type SupplierQuery struct {
	*queries.WrappedQuerySet[*SupplierModel, *SupplierQuery, *queries.QuerySet[*SupplierModel]]
}

func SuppliersQuery() *SupplierQuery {
	supplierQs := &SupplierQuery{}
	supplierQs.WrappedQuerySet = queries.WrapQuerySet[*SupplierModel](
		queries.GetQuerySet(&SupplierModel{}),
		supplierQs,
	)
	return supplierQs
}

func (qs *SupplierQuery) CloneQuerySet(wrapped *queries.WrappedQuerySet[*SupplierModel, *SupplierQuery, *queries.QuerySet[*SupplierModel]]) *SupplierQuery {
	return &SupplierQuery{
		WrappedQuerySet: wrapped,
	}
}

func (qs *SupplierQuery) ForCapabilities[CAPABILITY ~string](capability ...CAPABILITY) *SupplierQuery {
	var q = make([]expr.Expression, 0, len(capability))
	for _, c := range capability {
		q = append(q, expr.Q("Capabilities__contains", c))
	}

	if len(q) == 0 {
		return qs.Filter(q[0])
	}

	return qs.Filter(expr.And(q...))
}

func (qs *SupplierQuery) BoundSuppliers(r *http.Request) ([]BoundSupplierBackend, error) {
	qs = qs.OrderBy("Enabled")

	count, rows, err := qs.IterAll()
	if err != nil {
		return nil, errors.Wrap(err, "SuppliersQuery")
	}

	bound := make([]BoundSupplierBackend, 0, count)
	for row, err := range rows {
		if err != nil {
			return nil, errors.Wrap(err, "SuppliersQuery")
		}

		backend, ok := RetrieveSupplier(row.Object.InternalName)
		if !ok {
			backend = &Supplier{
				Name:      row.Object.InternalName,
				TextLabel: trans.S(row.Object.InternalName),
			}
		}

		if countriesObj, ok := backend.(LocalizedSupplierBackend); ok && trans.Enabled(qs.Context()) {
			tag, err := translations.TagFromRequest(translations.LOCALE_PARAM, r)
			if err != nil {
				logger.Ctx(r.Context()).
					NameSpace("shop").
					NameSpace("suppliers").
					With("supplier", row.Object.InternalName, "err", err).
					Warn(r.Context(), "error parsing locale from request")
				tag = trans.LocaleFromContext(qs.Context())
			}

			matcher := trans.NewMatcher([]trans.Tag{trans.Tag(tag)})
			countries := countriesObj.Countries()
			matched, _, ok := matcher.Match(countries...)
			if matched == trans.Und || !ok {
				continue
			}
		}

		bound = append(bound, BoundSupplierBackend{
			Context:         qs.Context(),
			Instance:        row.Object,
			SupplierBackend: backend,
		})
	}

	slices.SortStableFunc(bound, func(a, b BoundSupplierBackend) int {
		if a.Instance.Enabled != b.Instance.Enabled {
			if a.Instance.Enabled {
				return -1
			}
			return 1
		}

		return cmp.Or(
			cmp.Compare(a.Ordering(), b.Ordering()),
			cmp.Compare(a.InternalName(), b.InternalName()),
		)
	})

	return bound, nil
}

// A helper function to check if suppliers need to be created in the database
func (qs *SupplierQuery) RequiresSync() (bool, error) {
	var (
		groups  = make([]string, 0, SupplierBackendCount())
		groupsM = make(map[string]SupplierBackend)
	)
	for _, supplier := range IterSupplierBackends(true) {
		groups = append(groups, supplier.InternalName())
		groupsM[supplier.InternalName()] = supplier
	}

	objs, err := qs.Filter("InternalName__in", groups).All()
	if err != nil {
		return false, err
	}

	if len(objs) != len(groups) {
		return true, nil
	}

	for _, row := range objs {
		backend := groupsM[row.Object.InternalName]
		capabilities := capabilities.ObjectCapabilities(backend)
		if capabilities.CapabilityString() != row.Object.Capabilities {
			return true, nil
		}
	}

	return false, nil
}

// A helper function to automatically create all suppliers in the database
func (qs *SupplierQuery) Sync() error {
	qs = qs.Clone()

	tx, err := qs.GetOrCreateTransaction()
	if err != nil {
		return fmt.Errorf("suppliers.SupplierQuery.Sync/GetOrCreateTransaction: %w", err)
	}

	defer tx.Rollback(qs.Context())

	var (
		supplierNames = make([]string, 0, SupplierBackendCount())
		suppliersMap  = make(map[string]SupplierBackend)
	)

	for _, supplier := range IterSupplierBackends(false) {
		supplierNames = append(supplierNames, supplier.InternalName())
		suppliersMap[supplier.InternalName()] = supplier
	}

	if len(supplierNames) == 0 {
		_, err := qs.BulkUpdate(expr.As("Enabled", expr.V(false)))
		if err != nil && !errors.Is(err, errors.NoRows) {
			return err
		}
		return tx.Commit(qs.Context())
	}

	var infos = make(map[string]*SupplierModel, len(supplierNames))
	for _, name := range supplierNames {
		capabilities := capabilities.ObjectCapabilities(suppliersMap[name])

		infos[name] = &SupplierModel{
			InternalName: name,
			Enabled:      true,
			Capabilities: capabilities.CapabilityString(),
		}
	}

	_, err = qs.
		Filter(
			expr.Q("InternalName__in", supplierNames).Not(true),
		).
		BulkUpdate(
			expr.As("Enabled", expr.V(false)),
		)
	if err != nil && !errors.Is(err, errors.NoRows) {
		return err
	}

	forUpdate := make([]any, 0)
	notFound := make([]*SupplierModel, 0)
	foundSuppliers := make(map[string]struct{})
	rows, err := qs.Filter(expr.Q("InternalName__in", supplierNames)).All()
	if err != nil {
		return err
	}

	for _, row := range rows {
		foundSuppliers[row.Object.InternalName] = struct{}{}

		supplierFromRegistry := infos[row.Object.InternalName]
		if row.Object.Capabilities != supplierFromRegistry.Capabilities {
			forUpdate = append(forUpdate, queries.BulkUpdateQuerySet(
				queries.GetQuerySet(&SupplierModel{}).
					Filter("InternalName", supplierFromRegistry.InternalName),
				expr.As("Capabilities", expr.V(supplierFromRegistry.Capabilities)),
			))
		}
	}

	for _, supplierName := range supplierNames {
		if _, ok := foundSuppliers[supplierName]; !ok {
			notFound = append(notFound, infos[supplierName])
		}
	}

	if len(forUpdate) == 0 && len(notFound) == 0 {
		return tx.Commit(qs.Context())
	}

	if len(forUpdate) > 0 {
		_, err = qs.BulkUpdate(forUpdate...)
		if err != nil {
			return errors.Wrap(err, "SuppliersQuery.BulkCreate")
		}
	}

	if len(notFound) > 0 {
		_, err = qs.BulkCreate(notFound)
		if err != nil {
			return errors.Wrap(err, "SuppliersQuery.BulkCreate")
		}
	}

	return tx.Commit(qs.Context())
}
