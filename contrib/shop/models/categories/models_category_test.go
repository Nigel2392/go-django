//go:build test
// +build test

package categories_test

import (
	"context"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/shop/models/categories"
	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	_ "github.com/Nigel2392/go-django/queries/src/fields/formfields"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/forms/formsets"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
)

func TestMain(m *testing.M) {
	testing.Init()
	flag.Parse()

	var which, db = testdb.Open()
	var settings = map[string]interface{}{
		django.APPVAR_DATABASE: db,
	}

	logger.Setup(&logger.Logger{
		Level:       logger.DBG,
		WrapPrefix:  logger.ColoredLogWrapper,
		OutputDebug: os.Stdout,
		OutputInfo:  os.Stdout,
		OutputWarn:  os.Stdout,
		OutputError: os.Stdout,
	})

	django.App(
		django.Configure(settings),
		django.Flag(django.FlagSkipCmds, django.FlagSkipChecks),
	)

	logger.Debugf("Using %s database for shop/models tests", which)

	if !testing.Verbose() {
		logger.SetLevel(logger.WRN)
	}

	var tables = quest.Table[*testing.T](nil, &categories.Category{})
	tables.IfNotExists = true
	tables.Create()
	defer tables.Drop()

	_ = attrs.ResetDefinitions.Send(context.Background(), nil)

	exitCode := m.Run()
	os.Exit(exitCode)
}

func clearCategories(t *testing.T) {
	t.Helper()
	// shop_category has ON DELETE RESTRICT on parent_id, so delete child rows before roots.
	if _, err := queries.GetQuerySet(&categories.Category{}).
		Filter("ParentCategory__isnull", false).
		Delete(); err != nil {
		t.Fatalf("failed to delete child Category rows: %v", err)
	}
	if _, err := queries.GetQuerySet(&categories.Category{}).Delete(); err != nil {
		t.Fatalf("failed to clear Category table: %v", err)
	}
}

func categoryAdminPanels() []admin.Panel {
	// Mirrors contrib/shop/app.go Category EditView panels.
	return []admin.Panel{
		admin.FieldPanel("Name"),
		admin.FieldPanel("Slug"),
		admin.FieldPanel("ParentCategory"),
		&admin.ModelFormPanel[*categories.Category, modelforms.ModelForm[*categories.Category]]{
			TargetType: &categories.Category{},
			FieldName:  "Children",
			Classname:  "collapsible",
			MinNum:     1,
			Panels: []admin.Panel{
				admin.FieldPanel("Name"),
				admin.FieldPanel("Slug"),
			},
		},
	}
}

func newCategoryAdminForm(req *http.Request, cat *categories.Category) *admin.AdminForm[modelforms.ModelForm[*categories.Category], *categories.Category] {
	if req == nil {
		req = httptest.NewRequest(http.MethodGet, "/admin/shop/category", nil)
	}
	mf := modelforms.NewBaseModelForm(req.Context(), cat)
	var iface modelforms.ModelForm[*categories.Category] = mf
	af := admin.NewAdminForm(req, iface, categoryAdminPanels()...)
	af.Load()
	return af
}

func unwrapCategoryChildrenFormSet(t *testing.T, af *admin.AdminForm[modelforms.ModelForm[*categories.Category], *categories.Category]) formsets.ListFormSet[modelforms.ModelForm[*categories.Category]] {
	t.Helper()
	fs := af.FormSet()
	if fs == nil {
		t.Fatalf("expected non-nil FormSet() from Category AdminForm with Children ModelFormPanel")
	}
	subForms, err := fs.Forms()
	if err != nil {
		t.Fatalf("FormSet().Forms() failed: %v", err)
	}
	if len(subForms) != 1 {
		t.Fatalf("expected 1 panel formset in AdminForm.FormSet(), got %d", len(subForms))
	}
	if wrapper, ok := subForms[0].(interface {
		Form() formsets.BaseFormSetForm
	}); ok {
		subForms[0] = wrapper.Form()
	}
	childrenFS, ok := subForms[0].(formsets.ListFormSet[modelforms.ModelForm[*categories.Category]])
	if !ok {
		t.Fatalf("expected ListFormSet[ModelForm[*categories.Category]], got %T", subForms[0])
	}
	return childrenFS
}
