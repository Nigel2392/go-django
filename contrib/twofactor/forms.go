package twofactor

import (
	"net/http"

	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/forms/widgets"
)

type CodeForm struct {
	*forms.BaseForm
}

func newCodeForm(r *http.Request, label, helpText any) *CodeForm {
	var f = &CodeForm{
		BaseForm: forms.NewBaseForm(
			r.Context(),
			forms.WithRequestData(http.MethodPost, r),
		),
	}

	f.AddField(
		"code",
		fields.CharField(
			fields.Label(label),
			fields.HelpText(helpText),
			fields.Required(true),
			fields.MinLength(6),
			fields.MaxLength(32),
			fields.Widget(widgets.NewTextInput(map[string]string{
				"autocomplete": "one-time-code",
				"inputmode":    "text",
				"placeholder":  trans.T(r.Context(), "123456"),
				"autofocus":    "autofocus",
			})),
		),
	)

	return forms.Initialize(f)
}

func (f *CodeForm) Code() string {
	var data = f.CleanedData()
	var code, _ = data["code"].(string)
	return code
}
