package categories

import (
	"context"
	stderrors "errors"
	"fmt"
	"strings"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/contrib/chooser"
	"github.com/Nigel2392/go-django/contrib/translations"
	"github.com/Nigel2392/go-django/contrib/treenode"
	queries "github.com/Nigel2392/go-django/queries/src"
	qerrors "github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/gosimple/slug"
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

var (
	_ queries.ActsBeforeCreate   = (*Category)(nil)
	_ queries.ActsBeforeUpdate   = (*Category)(nil)
	_ treenode.ActsAfterMoveNode = (*Category)(nil)
	_ treenode.ActsOnFixTree     = (*Category)(nil)
	_ treenode.Traversable       = (*Category)(nil)
	_ treenode.URLPathProvider   = (*Category)(nil)
)

type Category struct {
	treenode.TreeNode[*Category]
	translations.TranslatableMixin[*Category]
	ID      uint64
	Name    string
	Slug    string
	URLPath string
}

func (*Category) TraverseBy() string   { return "Slug" }
func (*Category) URLPathField() string { return "URLPath" }

// SetURLPath computes and assigns c.URLPath from parent.URLPath and c.Slug
// (generating c.Slug from c.Name if empty), returning (newPath, oldPath).
func (c *Category) SetURLPath(parent *Category) (newPath, oldPath string) {
	oldPath = c.URLPath
	if c.Slug == "" && c.Name != "" {
		c.Slug = slug.Make(c.Name)
	}

	cleanSlug := strings.Trim(c.Slug, "/")
	if parent == nil {
		c.URLPath = "/" + cleanSlug
		return c.URLPath, oldPath
	}

	parentPath := parent.URLPath
	if parentPath == "" && parent.Slug != "" {
		parentPath = "/" + strings.Trim(parent.Slug, "/")
	}
	parentPath = strings.TrimRight(parentPath, "/")
	if parentPath == "" {
		c.URLPath = "/" + cleanSlug
	} else {
		c.URLPath = parentPath + "/" + cleanSlug
	}
	return c.URLPath, oldPath
}

func (c *Category) BeforeCreate(ctx context.Context) error {
	if err := c.TranslatableMixin.BeforeCreate(ctx); err != nil {
		return err
	}
	parent, _ := treenode.ParentFromContext[*Category](ctx)
	c.SetURLPath(parent)
	return nil
}

func (c *Category) BeforeUpdate(ctx context.Context) error {
	if treenode.InFixTree(ctx) || c.ID == 0 {
		return nil
	}

	oldRow, err := queries.GetQuerySet(&Category{}).
		WithContext(ctx).
		Select("ID", "Path", "Depth", "Slug", "URLPath").
		Filter("ID", c.ID).
		Get()
	if err != nil {
		if stderrors.Is(err, qerrors.NoRows) {
			parent, _ := treenode.ParentFromContext[*Category](ctx)
			c.SetURLPath(parent)
			return nil
		}
		return err
	}

	old := oldRow.Object
	parent, hasParent := treenode.ParentFromContext[*Category](ctx)
	if !hasParent && old.Depth > 0 && old.Path != "" {
		p, err := treenode.NewTreeQuerySet(&Category{}).
			WithContext(ctx).
			ParentNode(old.Path, int(old.Depth))
		if err != nil && !stderrors.Is(err, qerrors.NoRows) && !stderrors.Is(err, treenode.ErrNodeIsRoot) {
			return err
		}
		parent = p
	}

	if c.Slug == "" {
		c.Slug = old.Slug
	}
	newURLPath, _ := c.SetURLPath(parent)
	if newURLPath == old.URLPath {
		return nil
	}

	// Ensure c.URLPath itself is persisted even when Update used a narrow Select (e.g. Select("Slug")).
	if _, err := queries.GetQuerySet(&Category{}).
		WithContext(ctx).
		Select("URLPath").
		Filter("ID", c.ID).
		ExplicitSave().
		BulkUpdate(expr.As("URLPath", expr.V(newURLPath))); err != nil {
		return err
	}

	if old.Path == "" {
		return nil
	}
	return cascadeDescendantURLPaths(ctx, old.Path, old.Depth, old.URLPath, newURLPath)
}

func (c *Category) AfterMoveNode(ctx context.Context) error {
	parent, _ := treenode.ParentFromContext[*Category](ctx)
	newURLPath, oldURLPath := c.SetURLPath(parent)
	if newURLPath == oldURLPath {
		return nil
	}

	if oldURLPath != "" {
		_, err := treenode.NewTreeQuerySet(&Category{}).
			WithContext(ctx).
			DescendantOf(c, true).
			Base().
			Select("URLPath").
			ExplicitSave().
			BulkUpdate(
				expr.As("URLPath", expr.CONCAT(
					expr.V(newURLPath),
					expr.SUBSTR("URLPath", len(oldURLPath)+1, nil),
				)),
			)
		return err
	}

	if _, err := queries.GetQuerySet(&Category{}).
		WithContext(ctx).
		Select("URLPath").
		Filter("ID", c.ID).
		ExplicitSave().
		BulkUpdate(expr.As("URLPath", expr.V(newURLPath))); err != nil {
		return err
	}
	return cascadeDescendantURLPaths(ctx, c.Path, c.Depth, "", newURLPath)
}

func (c *Category) FixTreeNode(ctx context.Context) ([]string, error) {
	parent, _ := treenode.ParentFromContext[*Category](ctx)
	newURLPath, oldURLPath := c.SetURLPath(parent)
	if newURLPath == oldURLPath {
		return nil, nil
	}
	return []string{"URLPath"}, nil
}

func cascadeDescendantURLPaths(ctx context.Context, treePath string, treeDepth int64, oldPrefix, newPrefix string) error {
	descQS := treenode.NewTreeQuerySet(&Category{}).
		WithContext(ctx).
		Descendants(treePath, treeDepth)

	if oldPrefix != "" {
		_, err := descQS.
			Base().
			Select("URLPath").
			ExplicitSave().
			BulkUpdate(
				expr.As("URLPath", expr.CONCAT(
					expr.V(newPrefix),
					expr.SUBSTR("URLPath", len(oldPrefix)+1, nil),
				)),
			)
		return err
	}

	descendants, err := descQS.OrderBy("Path").AllNodes()
	if err != nil {
		return err
	}
	if len(descendants) == 0 {
		return nil
	}

	byPath := map[string]*Category{
		treePath: {URLPath: newPrefix},
	}
	cfg := treenode.TreePathConfig(&Category{})
	for _, desc := range descendants {
		parentPath, err := cfg.AncestorPath(desc.Path, 1)
		if err != nil {
			return err
		}
		parent := byPath[parentPath]
		desc.SetURLPath(parent)
		byPath[desc.Path] = desc
		if _, err := queries.GetQuerySet(&Category{}).
			WithContext(ctx).
			Select("URLPath").
			Filter("ID", desc.ID).
			ExplicitSave().
			BulkUpdate(expr.As("URLPath", expr.V(desc.URLPath))); err != nil {
			return err
		}
	}
	return nil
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
		fattrs.Field(c, "URLPath", &c.URLPath, func() fattrs.PtrFieldConfig[*Category, string] {
			return fattrs.PtrFieldConfig[*Category, string]{
				Blank:    true,
				ReadOnly: true,
			}
		}),
	)
}
