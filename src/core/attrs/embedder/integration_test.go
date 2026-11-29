package embedder_test

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Nigel2392/versatile/embedders"
)

type treeModel interface {
	TreeNodeObject() *treeNode[treeModel]
}

type treeNode[T treeModel] struct {
	Path     string
	Depth    int64
	Numchild int64

	owner            treeModel
	parent           treeModel
	registeredFields map[string]reflect.StructField
}

func (n *treeNode[T]) TreeNodeObject() *treeNode[treeModel] {
	return (*treeNode[treeModel])(n)
}

func (n *treeNode[T]) RegisterEmbedded(_ context.Context, _ treeModel, field reflect.StructField) {
	if field.Anonymous {
		return
	}
	n.registeredFields = make(map[string]reflect.StructField)
	for _, name := range []string{"Path", "Depth", "Numchild"} {
		nodeField, _ := reflect.TypeFor[treeNode[T]]().FieldByName(name)
		// The outer model must be able to resolve the child field by index.
		nodeField.Index = append(field.Index, nodeField.Index...)
		n.registeredFields[name] = nodeField
	}
}

func (n *treeNode[T]) SetupEmbedded(_ context.Context, owner treeModel) error {
	model, ok := owner.(T)
	if !ok || model.TreeNodeObject() != n.TreeNodeObject() {
		return fmt.Errorf("cannot bind tree node to %T", owner)
	}
	if n.owner != treeModel(model) {
		// A copied node's cached parent belongs to its previous owner.
		n.parent = nil
	}
	n.owner = model
	return nil
}

type treeShelf struct {
	treeNode[*treeShelf]
	Label string
}

type treeArchive struct {
	Name string
	Node *treeNode[*treeArchive]
}

func (a *treeArchive) TreeNodeObject() *treeNode[treeModel] {
	return a.Node.TreeNodeObject()
}

type treeLabel struct {
	treeNode[treeModel]
	Code string
}

type archivedTree struct {
	Location string
	Active   bool
	Archive  *treeArchive
}

type detachedTree struct {
	Node     *treeNode[treeModel]
	expected treeNode[treeModel] `embedder:"-"`
}

func (d *detachedTree) TreeNodeObject() *treeNode[treeModel] { return &d.expected }

func TestTreeNodeRegistry(t *testing.T) {
	register := embedders.Registry[func(context.Context) error](
		embedders.Names("RegisterEmbedded"),
		embedders.ContextArg(false),
		embedders.EmbedValue(false, embedders.Ascend[treeModel](1)),
		embedders.EmbedValue(false, embedders.STRUCT_FIELD),
	)
	setup := embedders.Registry[func(context.Context) error](
		embedders.Names("SetupEmbedded"),
		embedders.ContextArg(false),
		embedders.EmbedValue(false, embedders.Ascend[treeModel](1)),
	)
	for _, obj := range []treeModel{&treeShelf{}, &treeArchive{}, &treeLabel{}} {
		register.Register(obj)
		setup.Register(obj)
		if register.Count(obj) != 1 || setup.Count(obj) != 1 {
			t.Fatalf("%T should have one registration hook and one setup hook", obj)
		}
	}

	t.Run("anonymous value and copied owner", func(t *testing.T) {
		root := &treeShelf{Label: "Fiction"}
		child := &treeShelf{Label: "Novels"}
		for _, obj := range []*treeShelf{root, child} {
			if err := register.Call(obj, t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := setup.Call(obj, t.Context()); err != nil {
				t.Fatal(err)
			}
			if obj.owner != obj || len(obj.registeredFields) != 0 {
				t.Fatalf("unexpected owner or field registration for %q", obj.Label)
			}
		}
		child.parent = root
		copyOfChild := *child
		if err := setup.Call(&copyOfChild, t.Context()); err != nil {
			t.Fatal(err)
		}
		if copyOfChild.owner != &copyOfChild || copyOfChild.parent != nil || child.owner != child || child.parent != root {
			t.Fatal("copy did not rebind to its own node and clear its cached parent")
		}
		if err := root.treeNode.SetupEmbedded(t.Context(), child); err == nil || root.owner != root {
			t.Fatalf("binding the node to another owner returned %v", err)
		}
	})

	t.Run("named nil pointer and field registration", func(t *testing.T) {
		model := &treeArchive{Name: "Main archive"}
		if err := register.Call(model, t.Context()); err != nil {
			t.Fatal(err)
		}
		if model.Node == nil || len(model.Node.registeredFields) != 3 {
			t.Fatal("registration did not create the node and expose its three fields")
		}
		loaded := &treeArchive{}
		if err := setup.Call(loaded, t.Context()); err != nil {
			t.Fatal(err)
		}
		if loaded.Node == nil || loaded.Node == model.Node || loaded.Node.owner != loaded {
			t.Fatal("setup did not allocate and bind a node for the new instance")
		}
		field := model.Node.registeredFields["Numchild"]
		if len(field.Index) != 2 || field.Index[0] != 1 {
			t.Fatalf("Numchild index = %v", field.Index)
		}
		reflect.ValueOf(loaded).Elem().FieldByIndex(field.Index).SetInt(7)
		if loaded.Node.Numchild != 7 || model.Node.Numchild != 0 {
			t.Fatal("field index did not resolve to the new instance's node")
		}
	})

	t.Run("named pointer keeps its data and cached parent on repeated setup", func(t *testing.T) {
		parent := &treeArchive{}
		node := &treeNode[*treeArchive]{Path: "00010001", Depth: 1, Numchild: 2}
		child := &treeArchive{Node: node}
		if err := setup.Call(child, t.Context()); err != nil {
			t.Fatal(err)
		}
		node.parent = parent
		if err := setup.Call(child, t.Context()); err != nil {
			t.Fatal(err)
		}
		if child.Node != node || node.owner != child || node.parent != parent {
			t.Fatal("setup replaced an initialized node or reset its parent for the same owner")
		}
		if node.Path != "00010001" || node.Depth != 1 || node.Numchild != 2 {
			t.Fatal("setup modified tree data")
		}
	})

	t.Run("nested named pointer indexes start at the direct owner", func(t *testing.T) {
		root := &archivedTree{}
		register.Register(root)
		setup.Register(root)
		value := reflect.ValueOf(root).Elem()
		if err := register.Call(value, t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := setup.Call(value, t.Context()); err != nil {
			t.Fatal(err)
		}
		if root.Archive == nil || root.Archive.Node == nil || root.Archive.Node.owner != root.Archive {
			t.Fatal("setup did not allocate both pointers and bind to the inner archive")
		}
		field := root.Archive.Node.registeredFields["Path"]
		if !slices.Equal(field.Index, []int{1, 0}) {
			t.Fatalf("Path index = %v, want [1 0] from the archive", field.Index)
		}
		reflect.ValueOf(root.Archive).Elem().FieldByIndex(field.Index).SetString("0001")
		if root.Archive.Node.Path != "0001" {
			t.Fatal("the nested field metadata did not resolve to the registered node")
		}
	})

	t.Run("failed binding leaves the previous owner intact", func(t *testing.T) {
		label := &treeLabel{}
		if err := setup.Call(label, t.Context()); err != nil {
			t.Fatal(err)
		}
		parent := &treeLabel{}
		label.parent = parent
		wrongOwner := &detachedTree{Node: &label.treeNode}
		setup.Register(wrongOwner)
		err := setup.Call(wrongOwner, t.Context())
		if err == nil || !strings.HasPrefix(err.Error(), "Node: cannot bind tree node") {
			t.Fatalf("binding error = %v, want the failing node's field path", err)
		}
		if label.owner != label || label.parent != parent || wrongOwner.expected.owner != nil {
			t.Fatal("failed binding changed the original node or the unrelated expected node")
		}
	})

	t.Run("interface owner retains concrete model", func(t *testing.T) {
		model := &treeLabel{Code: "science"}
		if err := setup.Call(model, t.Context()); err != nil {
			t.Fatal(err)
		}
		if owner, ok := model.owner.(*treeLabel); !ok || owner != model {
			t.Fatalf("owner = %T %p, want *treeLabel %p", model.owner, model.owner, model)
		}
	})
}

type specificModel interface {
	SpecificObject() *specificBinding
	PrimaryKey() int64
}

type specificBinding struct {
	Instance    specificModel
	SpecificID  string
	contentType reflect.Type
	owner       specificModel
}

func (b *specificBinding) SpecificObject() *specificBinding { return b }

type registeringKey struct{}

func (b *specificBinding) SetupEmbedded(ctx context.Context, owner specificModel) {
	b.bind(ctx, owner)
	if registering, _ := ctx.Value(registeringKey{}).(bool); !registering {
		b.populateID()
	}
}

func (b *specificBinding) PreSaveEmbedded(ctx context.Context, owner specificModel) {
	b.bind(ctx, owner)
	b.populateID()
}

func (b *specificBinding) bind(ctx context.Context, owner specificModel) {
	b.owner = owner
	root, ok := embedders.RootContext(ctx).Root.(specificModel)
	// Only an outer model sharing this binding can become the specific instance.
	if ok && reflect.TypeOf(root) != reflect.TypeOf(owner) && root.SpecificObject() == b {
		b.Instance = root
	}
	if b.Instance != nil && b.contentType == nil {
		b.contentType = reflect.TypeOf(b.Instance)
	}
}

func (b *specificBinding) populateID() {
	if b.Instance != nil && b.SpecificID == "" {
		if pk := b.Instance.PrimaryKey(); pk != 0 {
			b.SpecificID = strconv.FormatInt(pk, 10)
		}
	}
}

type genericComment[T any] struct {
	specificBinding
	ID   int64
	Text string
}

func (b *genericComment[T]) PrimaryKey() int64 { return b.ID }

type commentWithAuthor struct {
	*genericComment[commentWithAuthor]
	Author string
}

type commentReaction struct {
	Comment *genericComment[commentWithAuthor]
}

type relatedComment struct {
	*genericComment[relatedComment]
	Related *genericComment[commentWithAuthor]
}

func TestSpecificRegistry(t *testing.T) {
	setup := embedders.Registry[func(context.Context) error](
		embedders.Names("SetupEmbedded"),
		embedders.ContextArg(false),
		embedders.EmbedValue(false, embedders.Ascend[specificModel](1)),
	)
	preSave := embedders.Registry[func(context.Context) error](
		embedders.Names("PreSaveEmbedded"),
		embedders.ContextArg(false),
		embedders.EmbedValue(false, embedders.Ascend[specificModel](1)),
	)
	for _, obj := range []any{&genericComment[commentWithAuthor]{}, &commentWithAuthor{}, &commentReaction{}} {
		setup.Register(obj)
		preSave.Register(obj)
		if setup.Count(obj) != 1 || preSave.Count(obj) != 1 {
			t.Fatalf("%T should have one setup hook and one pre-save hook", obj)
		}
	}

	t.Run("base model has no distinct specific instance", func(t *testing.T) {
		base := &genericComment[commentWithAuthor]{}
		if err := setup.Call(base, t.Context()); err != nil {
			t.Fatal(err)
		}
		if base.owner != base || base.Instance != nil {
			t.Fatal("specific binding should reference the base as owner only")
		}
	})

	t.Run("subtype uses the outer root and direct parent", func(t *testing.T) {
		subtype := &commentWithAuthor{Author: "Jane"}
		if err := setup.Call(subtype, t.Context()); err != nil {
			t.Fatal(err)
		}
		if subtype.genericComment == nil || subtype.owner != subtype.genericComment || subtype.Instance != subtype {
			t.Fatal("specific binding did not resolve both the direct parent and outer root")
		}
		owner := subtype.owner.(*genericComment[commentWithAuthor])
		owner.Text = "updated"
		if subtype.Text != "updated" {
			t.Fatal("specific binding owner did not point to the embedded base instance")
		}
	})

	t.Run("foreign key preserves the specific instance", func(t *testing.T) {
		subtype := &commentWithAuthor{genericComment: &genericComment[commentWithAuthor]{ID: 17}}
		if err := setup.Call(subtype, t.Context()); err != nil {
			t.Fatal(err)
		}
		reaction := &commentReaction{Comment: subtype.genericComment}
		if err := preSave.Call(reaction, t.Context()); err != nil {
			t.Fatal(err)
		}
		if reaction.Comment.Instance != subtype || reaction.Comment.owner != subtype.genericComment || reaction.Comment.SpecificID != "17" {
			t.Fatal("pre-save changed the foreign key's existing specific binding")
		}
	})

	t.Run("registration resolves the instance and defers its ID until pre-save", func(t *testing.T) {
		subtype := &commentWithAuthor{genericComment: &genericComment[commentWithAuthor]{ID: 19}}
		ctx := context.WithValue(t.Context(), registeringKey{}, true)
		if err := setup.Call(reflect.ValueOf(subtype).Elem(), ctx); err != nil {
			t.Fatal(err)
		}
		if subtype.Instance != subtype || subtype.contentType != reflect.TypeOf(subtype) || subtype.SpecificID != "" {
			t.Fatal("registration should resolve the reflected subtype and leave its ID empty")
		}
		if err := preSave.Call(subtype, ctx); err != nil {
			t.Fatal(err)
		}
		if subtype.SpecificID != "19" {
			t.Fatalf("specific ID = %q after pre-save, want 19", subtype.SpecificID)
		}
	})

	t.Run("existing explicit instance survives binding the base directly", func(t *testing.T) {
		subtype := &commentWithAuthor{genericComment: &genericComment[commentWithAuthor]{ID: 37}}
		base := &genericComment[commentWithAuthor]{specificBinding: specificBinding{Instance: subtype}}
		if err := setup.Call(base, t.Context()); err != nil {
			t.Fatal(err)
		}
		if base.owner != base || base.Instance != subtype || base.SpecificID != "37" {
			t.Fatal("setup should retain and use the explicitly selected subtype")
		}
	})

	t.Run("copied specific binding resolves to the copy without changing the original", func(t *testing.T) {
		subtype := &commentWithAuthor{genericComment: &genericComment[commentWithAuthor]{ID: 41}}
		if err := setup.Call(subtype, t.Context()); err != nil {
			t.Fatal(err)
		}
		baseCopy := *subtype.genericComment
		subtypeCopy := *subtype
		subtypeCopy.genericComment = &baseCopy
		if err := setup.Call(&subtypeCopy, t.Context()); err != nil {
			t.Fatal(err)
		}
		if baseCopy.owner != &baseCopy || baseCopy.Instance != &subtypeCopy || baseCopy.SpecificID != "41" {
			t.Fatal("setup did not replace both references in the copy while retaining its ID")
		}
		if subtype.owner != subtype.genericComment || subtype.Instance != subtype {
			t.Fatal("binding the copy affected the original subtype")
		}
	})

	t.Run("an unrelated specific root cannot claim a foreign key", func(t *testing.T) {
		author := &commentWithAuthor{genericComment: &genericComment[commentWithAuthor]{ID: 7}}
		if err := setup.Call(author, t.Context()); err != nil {
			t.Fatal(err)
		}
		root := &relatedComment{
			genericComment: &genericComment[relatedComment]{ID: 5},
			Related:        author.genericComment,
		}
		preSave.Register(root)
		if preSave.Count(root) != 2 {
			t.Fatal("both related fields should have their own pre-save hook")
		}
		if err := preSave.Call(root, t.Context()); err != nil {
			t.Fatal(err)
		}
		if root.Instance != root || root.SpecificID != "5" {
			t.Fatal("pre-save did not bind the root's own specific component")
		}
		if root.Related.Instance != author || root.Related.owner != author.genericComment || root.Related.SpecificID != "7" {
			t.Fatal("pre-save replaced the foreign key's specific instance with an unrelated root")
		}
	})
}
