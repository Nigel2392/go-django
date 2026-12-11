package treenode

import (
	"context"
	"fmt"
	"maps"
	"reflect"

	"github.com/Nigel2392/go-django/queries/src/migrator"
	"github.com/Nigel2392/go-django/queries/src/models"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/attrutils"
	pkgembed "github.com/Nigel2392/go-django/src/core/attrs/embedder"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
)

type Model interface {
	attrs.Definer
	TreeNodeObject() *TreeNode[Model]
}

type TypedModel[MODEL TypedModel[MODEL]] interface {
	Model
	Embedder() MODEL
	Parent(ctx context.Context, refresh ...bool) (parent MODEL, err error)
	AddChild(ctx context.Context, child MODEL) error
	Move(ctx context.Context, newParent MODEL) error
}

// TreeNode is a materialized-path tree node embedded in a model.
// The model includes TreeNode.Fields in its field definitions. Models embedding
// models.Model can forward SaveObject and DeleteObject to TreeNode to use tree
// operations for saves and deletes.
type TreeNode[EMBEDDER Model] struct {
	Annotations map[string]any `json:"annotations" attrs:"-"`

	Path     string `json:"path" attrs:"blank"`
	Depth    int64  `json:"depth" attrs:"blank;default=0"`
	Numchild int64  `json:"numchild" attrs:"blank;default=0"`

	embedder Model `json:"-" attrs:"-" proxy:"-"`

	// _parent is used to cache the parent node
	// It is not saved to the database and is only used for performance optimization
	_parent Model `json:"-" attrs:"-" proxy:"-"`
}

func (n *TreeNode[E]) TreeNodeObject() *TreeNode[Model] {
	return (*TreeNode[Model])(n)
}

func (n *TreeNode[E]) ID() any {
	return attrs.PrimaryKey(context.Background(), n.embedder)
}

func (n *TreeNode[E]) Embedder() E {
	return n.embedder.(E)
}

func (n *TreeNode[E]) RegisterEmbedded(_ context.Context, embedder attrs.Definer, field reflect.StructField) {
	if field.Anonymous {
		return
	}

	var ownerType = reflect.TypeOf(embedder).Elem()
	var nodeType = reflect.TypeOf(n).Elem()
	var index = field.Index[len(field.Index)-1]
	for _, name := range []string{"Path", "Depth", "Numchild"} {
		var treeField, _ = nodeType.FieldByName(name)
		treeField.Index = append([]int{index}, treeField.Index...)
		attrutils.AddStructField(ownerType, name, &treeField)
	}
}

func (n *TreeNode[E]) SetupEmbedded(_ context.Context, embedder attrs.Definer) error {
	var obj, ok = embedder.(E)
	if !ok || obj.TreeNodeObject() != n.TreeNodeObject() {
		return fmt.Errorf("cannot bind tree node to %T", embedder)
	}

	if n.embedder != Model(obj) {
		n._parent = nil
	}
	n.embedder = obj
	return nil
}

func (n *TreeNode[E]) TreeNodeFields(ctx context.Context, obj E, m *attrs.FieldsMap) error {
	fields, err := n.Fields(ctx, obj)
	if err != nil {
		return err
	}

	for _, field := range fields {
		name := field.Name()
		_, ok := m.Get(name)
		if !ok {
			m.Set(name, field)
		}
	}

	return nil
}

func (n *TreeNode[E]) Fields(ctx context.Context, obj attrs.Definer) ([]attrs.Field, error) {
	var owner, ok = obj.(E)
	if !ok {
		return nil, fmt.Errorf("cannot bind tree node fields to %T", obj)
	}
	if n == nil || n.embedder != obj {
		if err := pkgembed.Init.Bind(ctx, obj); err != nil {
			return nil, err
		}
		n = (*TreeNode[E])(owner.TreeNodeObject())
		if n == nil {
			return nil, fmt.Errorf("tree node is nil for %T", obj)
		}
	}

	return []attrs.Field{
		fattrs.Field(owner, "Path", &n.Path, func() fattrs.PtrFieldConfig[E, string] {
			return fattrs.PtrFieldConfig[E, string]{Blank: true}
		}),
		fattrs.Field(owner, "Depth", &n.Depth, func() fattrs.PtrFieldConfig[E, int64] {
			return fattrs.PtrFieldConfig[E, int64]{Blank: true, Default: int64(0)}
		}),
		fattrs.Field(owner, "Numchild", &n.Numchild, func() fattrs.PtrFieldConfig[E, int64] {
			return fattrs.PtrFieldConfig[E, int64]{Blank: true, Default: int64(0)}
		}),
	}, nil
}

func (n *TreeNode[E]) DatabaseIndexes(obj attrs.Definer) []migrator.Index {
	var model, ok = obj.(E)
	if !ok || model.TreeNodeObject() != n.TreeNodeObject() {
		return nil
	}
	return []migrator.Index{
		{Fields: []string{"Path"}, Unique: true},
	}
}

func (n *TreeNode[E]) IsRoot() bool {
	return n.Depth == 0
}

func (n *TreeNode[E]) SaveObject(ctx context.Context, cnf models.SaveConfig) (err error) {
	var creating = n.Path == "" || cnf.ForceCreate
	var querySet = NewTreeQuerySet(n.Embedder()).WithContext(ctx)
	if creating {
		err = querySet.AddRoot(n.Embedder())
	} else {
		err = querySet.UpdateNode(n.Embedder())
	}
	if err != nil {
		return fmt.Errorf("failed to save tree node: %w", err)
	}
	return nil
}

// Annotate adds annotations to the model.
// Annotations are key-value pairs that can be used to store additional
// information about the model, such as database annotations or custom data.
func (m *TreeNode[E]) Annotate(annotations map[string]any) {
	if len(annotations) == 0 {
		return
	}

	if m.Annotations == nil {
		m.Annotations = annotations
	} else {
		maps.Copy(m.Annotations, annotations)
	}
}

func (n *TreeNode[E]) DeleteObject(ctx context.Context) error {
	var querySet = NewTreeQuerySet(n.Embedder()).WithContext(ctx)
	_, err := querySet.Delete(n.Embedder())
	if err != nil {
		return fmt.Errorf("failed to delete tree node: %w", err)
	}
	return nil
}

func (n *TreeNode[E]) Ancestors(inclusive ...bool) *TreeQuerySet[E] {
	return NewTreeQuerySet(n.Embedder()).Ancestors(n.Path, n.Depth, inclusive...)
}

func (n *TreeNode[E]) Descendants(inclusive ...bool) *TreeQuerySet[E] {
	return NewTreeQuerySet(n.Embedder()).Descendants(n.Path, n.Depth, inclusive...)
}

func (n *TreeNode[E]) Children() *TreeQuerySet[E] {
	return NewTreeQuerySet(n.Embedder()).Children(n.Path, n.Depth)
}

func (n *TreeNode[E]) Siblings(inclusive ...bool) *TreeQuerySet[E] {
	return NewTreeQuerySet(n.Embedder()).Siblings(n.Path, n.Depth, inclusive...)
}

func (n *TreeNode[E]) Parent(ctx context.Context, refresh ...bool) (parent E, err error) {
	if n.Depth == 0 {
		return parent, nil
	}

	var refreshFlag bool
	if len(refresh) > 0 {
		refreshFlag = refresh[0]
	}

	if !refreshFlag && n._parent != nil {
		return n._parent.(E), nil
	}

	parent, err = NewTreeQuerySet(n.Embedder()).
		WithContext(ctx).
		ParentNode(n.Path, int(n.Depth))
	if err != nil {
		return parent, err
	}

	n._parent = parent
	return parent, nil
}

func (n *TreeNode[E]) AddChild(ctx context.Context, child E) error {
	if attrs.IsZero(child) {
		return fmt.Errorf("child node cannot be nil")
	}

	if ctx == nil {
		ctx = context.Background()
	}

	var err = NewTreeQuerySet(n.Embedder()).
		WithContext(ctx).
		AddChildren(n.Embedder(), child)
	if err != nil {
		return fmt.Errorf("failed to add child node: %w", err)
	}
	return nil
}

func (n *TreeNode[E]) Move(ctx context.Context, newParent E) error {
	if ctx == nil {
		ctx = context.Background()
	}

	var err = NewTreeQuerySet(n.Embedder()).
		WithContext(ctx).
		MoveNode(n.Embedder(), newParent)
	if err != nil {
		return fmt.Errorf("failed to move node: %w", err)
	}
	return nil
}
