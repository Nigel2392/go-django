package forms

import (
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin2/panels"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
)

func NewAdminForm[MODEL attrs.Definer](r *http.Request, instance MODEL, getPanels func(MODEL) []panels.Panel) *panels.PanelForm[*modelforms.BaseModelForm[MODEL], MODEL] {
	var panel = getPanels(instance)
	var form = modelforms.NewBaseModelForm(r.Context(), instance)
	var adminForm = panels.NewPanelForm(r, form, panel...)
	return adminForm
}
