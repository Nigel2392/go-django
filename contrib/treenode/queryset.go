package treenode

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/embedder"
	"github.com/Nigel2392/versatile/embedders"
)

func treeHookNameFunc(suffix string) func(reflect.Type) []string {
	return func(t reflect.Type) []string {
		var name = t.Name()
		if name == "" || strings.ToUpper(string(name[0])) != string(name[0]) {
			return nil
		}
		if parts := strings.SplitN(name, "[", 2); len(parts) > 1 {
			name = parts[0]
		}
		return []string{fmt.Sprintf("%s%s", name, suffix)}
	}
}

var (
	BeforeAddChildEmbedders = embedders.Registry[func(context.Context, attrs.Definer, attrs.Definer) error](
		embedders.NamesFunc(treeHookNameFunc("BeforeAddChild")),
		embedders.OnlyDirectEmbedders(true),
		embedders.ContextArg(true),
		embedders.Arg(false, reflect.TypeFor[attrs.Definer]()),
		embedders.Arg(false, reflect.TypeFor[attrs.Definer]()),
	)

	BeforeMoveNodeEmbedders = embedders.Registry[func(context.Context, attrs.Definer, attrs.Definer) error](
		embedders.NamesFunc(treeHookNameFunc("BeforeMoveNode")),
		embedders.OnlyDirectEmbedders(true),
		embedders.ContextArg(true),
		embedders.Arg(false, reflect.TypeFor[attrs.Definer]()),
		embedders.Arg(false, reflect.TypeFor[attrs.Definer]()),
	)

	AfterMoveNodeEmbedders = embedders.Registry[func(context.Context, attrs.Definer, attrs.Definer) error](
		embedders.NamesFunc(treeHookNameFunc("AfterMoveNode")),
		embedders.OnlyDirectEmbedders(true),
		embedders.ContextArg(true),
		embedders.Arg(false, reflect.TypeFor[attrs.Definer]()),
		embedders.Arg(false, reflect.TypeFor[attrs.Definer]()),
	)

	FixTreeNodeEmbedders = embedders.Registry[func(context.Context, attrs.Definer, attrs.Definer) ([]string, error)](
		embedders.NamesFunc(treeHookNameFunc("FixTreeNode")),
		embedders.OnlyDirectEmbedders(true),
		embedders.ContextArg(true),
		embedders.Arg(false, reflect.TypeFor[attrs.Definer]()),
		embedders.Arg(false, reflect.TypeFor[attrs.Definer]()),
	)
)

var _ queries.QuerySetCanClone[Model, *TreeQuerySet[Model], *queries.QuerySet[Model]] = (*TreeQuerySet[Model])(nil)

type TreeQuerySet[E Model] struct {
	*queries.WrappedQuerySet[E, *TreeQuerySet[E], *queries.QuerySet[E]]
	pathConfig pathConfig
}

func NewTreeQuerySet[E Model](model E) *TreeQuerySet[E] {
	var qs = &TreeQuerySet[E]{pathConfig: TreePathConfig(model)}
	qs.WrappedQuerySet = queries.WrapQuerySet[E](queries.GetQuerySet(model), qs)
	return qs
}

func (qs *TreeQuerySet[E]) CloneQuerySet(wrapped *queries.WrappedQuerySet[E, *TreeQuerySet[E], *queries.QuerySet[E]]) *TreeQuerySet[E] {
	return &TreeQuerySet[E]{
		WrappedQuerySet: wrapped,
		pathConfig:      qs.pathConfig,
	}
}

func (qs *TreeQuerySet[E]) RootNodes() *TreeQuerySet[E] {
	return qs.Filter("Depth", 0)
}

func variableBool(b ...bool) bool {
	var v bool
	if len(b) > 0 {
		v = b[0]
	}
	return v
}

func (qs *TreeQuerySet[E]) Ancestors(path string, depth int64, inclusive ...bool) *TreeQuerySet[E] {
	depth++

	var incl = variableBool(inclusive...)
	var paths = make([]string, 0, depth)
	var start = 0
	if !incl {
		start = 1
	}
	for i := start; i < int(depth); i++ {
		var path, err = qs.pathConfig.ancestorPath(path, int64(i))
		if err != nil {
			panic(errors.Wrapf(
				err, "failed to get ancestor path for %s at depth %d",
				path, i,
			))
		}
		paths = append(paths, path)
	}

	return qs.Filter("Path__in", paths)
}

func (qs *TreeQuerySet[E]) Descendants(path string, depth int64, inclusive ...bool) *TreeQuerySet[E] {
	var incl = variableBool(inclusive...)
	var exp = expr.And(
		expr.Expr("Path", expr.LOOKUP_STARTSWITH, path),
		expr.Expr("Depth", expr.LOOKUP_GT, depth),
	)

	if incl {
		exp = expr.Or[any](
			exp,
			expr.Expr("Path", expr.LOOKUP_EXACT, path),
		)
	}

	return qs.Filter(exp)
}

func (qs *TreeQuerySet[E]) Children(path string, depth int64) *TreeQuerySet[E] {
	return qs.Filter(
		expr.Expr("Path", expr.LOOKUP_STARTSWITH, path),
		expr.Expr("Depth", expr.LOOKUP_EXACT, depth+1),
	)
}

func (qs *TreeQuerySet[E]) Siblings(path string, depth int64, inclusive ...bool) *TreeQuerySet[E] {
	var incl = variableBool(inclusive...)
	var parentPath, err = qs.pathConfig.ancestorPath(path, 1)
	if err != nil {
		panic(errors.Wrapf(err, "failed to get parent path for %s", path))
	}

	qs = qs.Filter(
		expr.Expr("Path", expr.LOOKUP_STARTSWITH, parentPath),
		expr.Expr("Depth", expr.LOOKUP_EXACT, depth),
	)

	if !incl {
		qs = qs.Filter(
			expr.Expr("Path", expr.LOOKUP_EXACT, path).Not(true),
		)
	}

	return qs
}

func (qs *TreeQuerySet[E]) AncestorOf(node E, inclusive ...bool) *TreeQuerySet[E] {
	var n = node.TreeNodeObject()
	return qs.Ancestors(n.Path, n.Depth, inclusive...)
}

func (qs *TreeQuerySet[E]) DescendantOf(node E, inclusive ...bool) *TreeQuerySet[E] {
	var n = node.TreeNodeObject()
	return qs.Descendants(n.Path, n.Depth, inclusive...)
}

func (qs *TreeQuerySet[E]) ChildrenOf(node E) *TreeQuerySet[E] {
	var n = node.TreeNodeObject()
	return qs.Children(n.Path, n.Depth)
}

func (qs *TreeQuerySet[E]) SiblingsOf(node E, inclusive ...bool) *TreeQuerySet[E] {
	var n = node.TreeNodeObject()
	return qs.Siblings(n.Path, n.Depth, inclusive...)
}

func (qs *TreeQuerySet[E]) GetChildNodes(node E, offset int32, limit int32) ([]E, error) {
	return qs.ChildrenOf(node).
		Limit(int(limit)).
		Offset(int(offset)).
		OrderBy("Path").
		AllNodes()
}

func (qs *TreeQuerySet[E]) GetDescendants(path string, depth int64, offset int32, limit int32) ([]E, error) {
	return qs.Descendants(path, depth).
		Limit(int(limit)).
		Offset(int(offset)).
		OrderBy("Path").
		AllNodes()
}

func (qs *TreeQuerySet[E]) GetAncestors(path string, depth int64) ([]E, error) {
	return qs.Ancestors(path, depth).AllNodes()
}

// AddRoots creates new root nodes.
//
// The node path must be empty for each node.
func (qs *TreeQuerySet[E]) AddRoots(nodes ...E) error {
	if len(nodes) == 0 {
		return fmt.Errorf("no nodes provided")
	}

	var parent E
	return qs.addNodes(parent, nodes)
}

// AddRoot creates a new root node.
//
// For more information, see [TreeQuerySet.AddRoots].
func (qs *TreeQuerySet[E]) AddRoot(node E) error {
	return qs.AddRoots(node)
}

// AddChildren creates new child nodes.
//
// The parent node path must not be empty.
//
// The child node path must be empty.
func (qs *TreeQuerySet[E]) AddChildren(parent E, children ...E) error {
	if len(children) == 0 {
		return fmt.Errorf("no children provided")
	}

	if attrs.IsZero(parent) || parent.TreeNodeObject().Path == "" {
		return fmt.Errorf("parent path must not be empty")
	}

	return qs.addNodes(parent, children)
}

func (qs *TreeQuerySet[E]) addNodes(parent E, nodes []E) (err error) {
	qs = qs.Clone()
	transaction, err := qs.GetOrCreateTransaction()
	if err != nil {
		return errors.Wrap(err, "failed to start transaction")
	}
	defer transaction.Rollback(qs.Context())

	var (
		path       string
		depth      int64
		childCount int64
		siblings   = qs.RootNodes()
		hasParent  = !attrs.IsZero(parent)
		parentRow  E
	)
	if hasParent {
		parentRow, err = qs.getCurrentNode(parent)
		if err != nil {
			return errors.Wrap(err, "failed to get parent node")
		}
		var n = parentRow.TreeNodeObject()
		path, depth, childCount = n.Path, n.Depth+1, n.Numchild
		siblings = qs.Children(n.Path, n.Depth)
		qs = qs.WithContext(ContextWithParent(qs.Context(), parentRow))
	} else {
		qs = qs.WithContext(ContextWithParent(qs.Context(), parentRow))
	}

	next, err := siblings.nextPathNumber()
	if err != nil {
		return err
	}

	if int64(len(nodes)) > qs.pathConfig.maxPathNumber-next {
		return ErrTooManyAncestors
	}

	var seen = make(map[*TreeNode[Model]]struct{}, len(nodes))
	for _, node := range nodes {
		if err = qs.checkNode(node); err != nil {
			return err
		}
		if err = embedder.Init.Bind(qs.Context(), node); err != nil {
			return err
		}
		var n = node.TreeNodeObject()
		if n.Path != "" {
			return fmt.Errorf("node path must be empty")
		}
		if _, ok := seen[n]; ok {
			return fmt.Errorf("node was provided more than once")
		}
		seen[n] = struct{}{}
		if hasParent {
			BeforeAddChildEmbedders.Register(node)
			if err = BeforeAddChildEmbedders.Call(node, qs.Context(), parentRow, node); err != nil {
				return err
			}
		}
	}

	var depths = make([]int64, len(nodes))
	var primaryKeys = make([]any, len(nodes))
	defer func() {
		if err == nil {
			return
		}
		for i, node := range nodes {
			var n = node.TreeNodeObject()
			n.Path, n.Depth = "", depths[i]
			_ = attrs.SetPrimaryKey(qs.Context(), node, primaryKeys[i])
		}
	}()

	for i, node := range nodes {
		var n = node.TreeNodeObject()
		depths[i] = n.Depth
		primaryKeys[i] = attrs.PrimaryKey(qs.Context(), node)
		n.Path = path + qs.pathConfig.buildPathPart(next+int64(i))
		n.Depth = depth
	}

	if _, err = qs.Base().ExplicitSave().BulkCreate(nodes); err != nil {
		return errors.Wrap(err, "failed to create nodes")
	}

	if hasParent {
		if err = qs.updateNumchild(path, int64(len(nodes))); err != nil {
			return err
		}
	}

	if err = transaction.Commit(qs.Context()); err != nil {
		return errors.Wrap(err, "failed to commit transaction")
	}

	if hasParent {
		parent.TreeNodeObject().Numchild = childCount + int64(len(nodes))
		for _, node := range nodes {
			node.TreeNodeObject()._parent = parent
		}
	}
	return nil
}

// UpdateNode updates a node.
func (qs *TreeQuerySet[E]) UpdateNode(node E) error {
	if err := qs.checkNode(node); err != nil {
		return err
	}
	if node.TreeNodeObject().Path == "" {
		return fmt.Errorf("node path must not be empty")
	}

	var primary = qs.Meta().PrimaryKey()
	var pk = attrs.PrimaryKey(qs.Context(), node)
	if pk == "" || attrs.IsZero(pk) {
		return fmt.Errorf("node id must not be zero")
	}

	var base = qs.Base()
	var fields = base.Peek().Select
	if len(fields) == 0 {
		fields = attrs.GetModelMeta(node).Definitions().Fields()
	}
	var names = make([]any, 0, len(fields))
	for _, field := range fields {
		switch field.Name() {
		case primary.Name(), "Path", "Depth", "Numchild":
			continue
		}
		if queries.ForDBEdit(field) {
			names = append(names, field.Name())
		}
	}
	if len(names) == 0 {
		return nil
	}

	var updated, err = base.
		Select(names...).
		Filter(primary.Name(), pk).
		ExplicitSave().
		Update(node)
	if err != nil {
		return errors.Wrap(err, "failed to update node")
	}
	if queries.IsCommitContext(qs.Context()) && updated == 0 {
		return errors.NoChanges
	}
	return nil
}

func (qs *TreeQuerySet[E]) Create(E) (E, error) {
	panic("Create is not implemented for TreeQuerySet, use AddRoots or AddChildren instead or call qs.Base() for advanced usage")
}

func (qs *TreeQuerySet[E]) Update(E, ...any) (int64, error) {
	panic("Update is not implemented for TreeQuerySet, use UpdateNode instead or call qs.Base() for advanced usage")
}

func (qs *TreeQuerySet[E]) BulkCreate([]E) ([]E, error) {
	panic("BulkCreate is not implemented for TreeQuerySet, use AddRoots or AddChildren instead or call qs.Base() for advanced usage")
}

func (qs *TreeQuerySet[E]) BatchCreate([]E) ([]E, error) {
	panic("BatchCreate is not implemented for TreeQuerySet, use AddRoots or AddChildren instead or call qs.Base() for advanced usage")
}

func (qs *TreeQuerySet[E]) BulkUpdate(...any) (int64, error) {
	panic("BulkUpdate is not implemented for TreeQuerySet, use UpdateNode instead or call qs.Base() for advanced usage")
}

func (qs *TreeQuerySet[E]) BatchUpdate(...any) (int64, error) {
	panic("BatchUpdate is not implemented for TreeQuerySet, use UpdateNode instead or call qs.Base() for advanced usage")
}

// Delete deletes the given nodes and their descendants.
func (qs *TreeQuerySet[E]) Delete(nodes ...E) (int64, error) {
	if !queries.IsCommitContext(qs.Context()) {
		return 0, nil
	}

	var filtered = qs.Base().HasWhereClause()
	if filtered && len(nodes) > 0 {
		return 0, errors.ValueError.Wrapf(
			"QuerySet.Delete: cannot delete nodes when the QuerySet has a WHERE clause",
		)
	}
	if !filtered && len(nodes) == 0 {
		return qs.Base().Delete()
	}

	qs = qs.Clone()
	var transaction, err = qs.GetOrCreateTransaction()
	if err != nil {
		return 0, errors.Wrap(err, "failed to start transaction")
	}
	defer transaction.Rollback(qs.Context())

	var base = qs
	if filtered {
		nodes, err = qs.AllNodes()
		if err != nil {
			return 0, err
		}
		if len(nodes) == 0 {
			return 0, errors.NoRows
		}
		base = NewTreeQuerySet(qs.Meta().Model().(E)).WithContext(qs.Context())
	}

	var allNodesExpr = make([]*expr.ExprNode, 0, len(nodes))
	for _, node := range nodes {
		if attrs.IsZero(node) || node.TreeNodeObject().Path == "" {
			return 0, fmt.Errorf("node path must not be empty")
		}
		if !filtered {
			if _, err = base.getCurrentNode(node); err != nil {
				return 0, err
			}
		}
		allNodesExpr = append(allNodesExpr, expr.Expr("Path", expr.LOOKUP_STARTSWITH, node.TreeNodeObject().Path))
	}

	var subtree = base.Filter(expr.Or(allNodesExpr...))
	deletedNodes, err := subtree.AllNodes()
	if err != nil {
		return 0, err
	}
	if len(deletedNodes) == 0 {
		return 0, errors.NoRows
	}

	var paths = make(map[string]struct{}, len(deletedNodes))
	for _, node := range deletedNodes {
		paths[node.TreeNodeObject().Path] = struct{}{}
	}

	var parentNodePaths = make(map[string]int64)
	for path := range paths {
		if len(path) == qs.pathConfig.StepLen {
			continue
		}
		var parentPath, err = qs.pathConfig.ancestorPath(path, 1)
		if err != nil {
			return 0, errors.Wrapf(err, "failed to get parent path for node with path %s", path)
		}
		if _, deleted := paths[parentPath]; !deleted {
			parentNodePaths[parentPath]++
		}
	}

	deleted, err := subtree.Base().Delete()
	if err != nil {
		return 0, errors.Wrap(err, "failed to delete nodes")
	}
	if deleted != int64(len(deletedNodes)) {
		return 0, errors.NoChanges.Wrap("nodes changed before deletion")
	}

	for path, count := range parentNodePaths {
		if err = base.updateNumchild(path, -count); err != nil {
			return 0, err
		}
	}

	return deleted, transaction.Commit(qs.Context())
}

// MoveNode moves a node to a new parent.
//
// The node and new parent paths must not be empty or equal.
//
// The new parent must not be a descendant of the node.
func (qs *TreeQuerySet[E]) MoveNode(node E, newParent E) error {
	if attrs.IsZero(node) || node.TreeNodeObject().Path == "" {
		return fmt.Errorf("node path must not be empty")
	}
	if attrs.IsZero(newParent) || newParent.TreeNodeObject().Path == "" {
		return fmt.Errorf("new parent path must not be empty")
	}

	var n = node.TreeNodeObject()
	var parent = newParent.TreeNodeObject()
	if n.Path == parent.Path {
		return fmt.Errorf("node and new parent paths must not be the same: %q", n.Path)
	}
	if n.IsRoot() {
		return ErrNodeIsRoot
	}
	if strings.HasPrefix(parent.Path, n.Path) {
		return fmt.Errorf("new parent is a descendant of the node: %q", parent.Path)
	}

	qs = qs.Clone()
	var transaction, err = qs.GetOrCreateTransaction()
	if err != nil {
		return errors.Wrap(err, "failed to start transaction")
	}
	defer transaction.Rollback(qs.Context())

	current, err := qs.getCurrentNode(node)
	if err != nil {
		return err
	}
	if qs.Base().HasWhereClause() {
		qs = NewTreeQuerySet(qs.Meta().Model().(E)).WithContext(qs.Context())
	}
	oldParentPath, err := qs.pathConfig.ancestorPath(n.Path, 1)
	if err != nil {
		return errors.Wrap(err, "failed to get old parent path")
	}
	if oldParentPath == parent.Path {
		return nil
	}

	parentRow, err := qs.getCurrentNode(newParent)
	if err != nil {
		return errors.Wrap(err, "failed to get new parent node")
	}
	qs = qs.WithContext(ContextWithParent(qs.Context(), parentRow))

	BeforeMoveNodeEmbedders.Register(current)
	if err = BeforeMoveNodeEmbedders.Call(current, qs.Context(), current, parentRow); err != nil {
		return err
	}
	if hook, ok := any(current).(ActsBeforeMoveNode); ok {
		if err = hook.BeforeMoveNode(qs.Context()); err != nil {
			return err
		}
	}
	next, err := qs.ChildrenOf(parentRow).nextPathNumber()
	if err != nil {
		return err
	}
	if next >= qs.pathConfig.maxPathNumber {
		return ErrTooManyAncestors
	}

	var newPath = parent.Path + qs.pathConfig.buildPathPart(next)
	var newDepth = parentRow.TreeNodeObject().Depth + 1
	updated, err := qs.DescendantOf(current, true).
		Base().
		Select("Path", "Depth").
		ExplicitSave().
		BulkUpdate(
			expr.As("Path", expr.CONCAT(expr.V(newPath), expr.SUBSTR("Path", len(n.Path)+1, nil))),
			expr.As("Depth", expr.Logical("Depth").ADD(newDepth-current.TreeNodeObject().Depth)),
		)
	if err != nil {
		return errors.Wrap(err, "failed to update descendants")
	}
	if queries.IsCommitContext(qs.Context()) && updated == 0 {
		return errors.NoChanges.Wrapf("failed to update descendants for node with path %s", n.Path)
	}

	if err = qs.updateNumchild(oldParentPath, -1); err != nil {
		return err
	}
	if err = qs.updateNumchild(parent.Path, 1); err != nil {
		return err
	}

	current.TreeNodeObject().Path = newPath
	current.TreeNodeObject().Depth = newDepth
	current.TreeNodeObject()._parent = parentRow

	AfterMoveNodeEmbedders.Register(current)
	if err = AfterMoveNodeEmbedders.Call(current, qs.Context(), current, parentRow); err != nil {
		return err
	}
	if hook, ok := any(current).(ActsAfterMoveNode); ok {
		if err = hook.AfterMoveNode(qs.Context()); err != nil {
			return err
		}
	}

	if err = transaction.Commit(qs.Context()); err != nil {
		return errors.Wrap(err, "failed to commit transaction")
	}

	if n._parent != nil && n._parent.TreeNodeObject().Path == oldParentPath {
		n._parent.TreeNodeObject().Numchild--
	}
	n.Path, n.Depth = newPath, newDepth
	n._parent = newParent
	parent.Numchild = parentRow.TreeNodeObject().Numchild + 1
	return nil
}

func (qs *TreeQuerySet[E]) ParentNode(path string, depth int) (v E, err error) {
	if depth == 0 {
		return v, ErrNodeIsRoot
	}
	var parentPath string
	parentPath, err = qs.pathConfig.ancestorPath(path, 1)
	if err != nil {
		return v, err
	}
	return qs.GetNodeByPath(parentPath)
}

func (qs *TreeQuerySet[E]) AllNodes() ([]E, error) {
	var rows, err = qs.All()
	if err != nil {
		return nil, fmt.Errorf("failed to query nodes: %w", err)
	}
	var nodes = make([]E, 0, len(rows))
	for obj := range rows.Objects() {
		nodes = append(nodes, obj)
	}
	return nodes, nil
}

func (qs *TreeQuerySet[E]) GetNodeByID(id any) (v E, err error) {
	pk := qs.Meta().PrimaryKey()
	pkVal, err := queries.ParseFieldValue(pk, id)
	if err != nil {
		return v, err
	}
	row, err := qs.Filter(pk.Name(), pkVal).Get()
	if err != nil {
		return v, err
	}
	return row.Object, nil
}

func (qs *TreeQuerySet[E]) GetNodeByPath(path string) (v E, err error) {
	row, err := qs.Filter("Path", path).Get()
	if err != nil {
		return v, err
	}
	return row.Object, nil
}

func (qs *TreeQuerySet[E]) GetNodesByDepth(depth int64, offset int32, limit int32) ([]E, error) {
	return qs.Filter("Depth", depth).
		Limit(int(limit)).
		Offset(int(offset)).
		OrderBy("Path").
		AllNodes()
}

func (qs *TreeQuerySet[E]) GetNodesByIDs(ids any) ([]E, error) {
	return qs.Filter(fmt.Sprintf("%s__in", qs.Meta().PrimaryKey().Name()), ids).AllNodes()
}

func (qs *TreeQuerySet[E]) checkNode(node E) error {
	if attrs.IsZero(node) {
		return fmt.Errorf("node cannot be nil")
	}
	var model = qs.Meta().Model()
	if reflect.TypeOf(node) != reflect.TypeOf(model) {
		return fmt.Errorf("node %T does not belong to tree %T", node, model)
	}
	return nil
}

func (qs *TreeQuerySet[E]) getCurrentNode(node E) (v E, err error) {
	if err = qs.checkNode(node); err != nil {
		return v, err
	}
	var pk = attrs.PrimaryKey(qs.Context(), node)
	v, err = qs.GetNodeByID(pk)
	if err != nil {
		return v, err
	}
	if v.TreeNodeObject().Path != node.TreeNodeObject().Path {
		return v, errors.NoChanges.Wrapf("path changed for node with PK %v", pk)
	}
	return v, nil
}

func (qs *TreeQuerySet[E]) nextPathNumber() (int64, error) {
	var row, err = qs.Base().Select("Path").OrderBy("-Path").First()
	if errors.Is(err, errors.NoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, errors.Wrap(err, "failed to get last sibling")
	}

	return qs.pathConfig.lastPathNumber(row.Object.TreeNodeObject().Path)
}

func (qs *TreeQuerySet[E]) updateNumchild(path string, delta int64) error {
	var updated, err = qs.Base().
		Select("Numchild").
		Filter("Path", path).
		ExplicitSave().
		BulkUpdate(expr.As("Numchild", expr.Logical("Numchild").ADD(delta)))
	if err != nil {
		return errors.Wrap(err, "failed to update numchild for parent node")
	}
	if queries.IsCommitContext(qs.Context()) && updated == 0 {
		return errors.NoChanges.Wrapf("failed to update numchild for parent node with path %s", path)
	}
	return nil
}
