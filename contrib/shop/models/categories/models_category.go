package categories

import (
	"context"
	"fmt"
	"strings"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/contrib/chooser"
	"github.com/Nigel2392/go-django/contrib/translations"
	"github.com/Nigel2392/go-django/contrib/treenode"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
	"github.com/Nigel2392/go-django/src/core/trans"
)

type CategoryQuery struct {
	*queries.WrappedQuerySet[*Category, *CategoryQuery, *treenode.TreeQuerySet[*Category]]
}

func CategoryQueryset() *CategoryQuery {
	base := &CategoryQuery{}
	base.WrappedQuerySet = queries.WrapQuerySet[*Category](
		treenode.NewTreeQuerySet(&Category{}),
		base,
	)
	return base
}

func (c *CategoryQuery) CloneQuerySet(wrapped *queries.WrappedQuerySet[*Category, *CategoryQuery, *treenode.TreeQuerySet[*Category]]) *CategoryQuery {
	return &CategoryQuery{
		WrappedQuerySet: wrapped,
	}
}

var CategoryChooser = treenode.TreeNodeChooser(&chooser.ChooserDefinition[*Category]{
	Model: &Category{},
	Title: trans.S("Choose a category"),
	ListPage: &chooser.ChooserListPage[*Category]{
		Fields: []string{"Name", "Slug"},
		SearchFields: []searches.SearchField{
			{Name: "Name", Lookup: expr.LOOKUP_ICONTANS},
		},
	},
	CreatePage: &chooser.ChooserFormPage[*Category]{
		CreateView: admin.ChooserFormCreateView[*Category],
	},
})

type Category struct {
	treenode.TreeNode[*Category]
	translations.TranslatableMixin[*Category]
	ID   uint64
	Name string
	Slug string
}

func (c *Category) String() string {
	return c.Name
}

func (m *Category) ToString() string {
	if m == nil {
		return "<category:nil>"
	}

	if m.Name == "" {
		return fmt.Sprintf("<Category:%d>", m.ID)
	}

	var sb strings.Builder
	sb.WriteString(m.Name)

	switch {
	case m.Slug != "" && m.Locale != nil && m.Locale.LanguageTag != trans.Und:
		sb.WriteString(" (")
		sb.WriteString(m.Slug)
		sb.WriteString(" / ")
		sb.WriteString(m.Locale.LanguageTag.String())
		sb.WriteRune(')')

	case m.Locale != nil && m.Locale.LanguageTag != trans.Und:
		sb.WriteString(" (")
		sb.WriteString(m.Locale.LanguageTag.String())
		sb.WriteRune(')')

	case m.Slug != "":
		sb.WriteString(" (")
		sb.WriteString(m.Slug)
		sb.WriteRune(')')
	}

	return sb.String()
}

func (c *Category) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, c,
		fattrs.Field(c, "ID", &c.ID, func() fattrs.PtrFieldConfig[*Category, uint64] {
			return fattrs.PtrFieldConfig[*Category, uint64]{
				Primary:  true,
				ReadOnly: true,
			}
		}),
		fattrs.Field(c, "Name", &c.Name, func() fattrs.PtrFieldConfig[*Category, string] {
			return fattrs.PtrFieldConfig[*Category, string]{
				MinLength: 2,
				MaxLength: 75,
				Blank:     false,
			}
		}),
		fattrs.Field(c, "Slug", &c.Slug, func() fattrs.PtrFieldConfig[*Category, string] {
			return fattrs.PtrFieldConfig[*Category, string]{
				MinLength: 2,
				MaxLength: 75,
				Blank:     false,
			}
		}),
	)
}
