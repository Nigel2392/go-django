package panels

import "github.com/Nigel2392/go-django/internal/forms"

type FORM_ORDERING int

const (
	FORM_ORDERING_PRE  FORM_ORDERING = -1
	FORM_ORDERING_NONE FORM_ORDERING = 0
	FORM_ORDERING_POST FORM_ORDERING = 1
)

type ClusterOrderableForm interface {
	FormOrder() FORM_ORDERING
}

type PostSaveForm interface {
	FormField() string
	ParentField() string
}

type ClusterOrderableFormT[FORMTYPE forms.Minimum] interface {
	Form() FORMTYPE
	ClusterOrderableForm
}
