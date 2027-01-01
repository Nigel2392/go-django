package treenode

import (
	"slices"
	"strings"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

// FixTree compacts paths and recalculates depth and child counts for the full tree.
// Sibling order and parent relationships are taken from the existing paths.
// A filtered queryset or a tree with malformed paths or missing parents returns an error.
// An already compact, nonempty tree returns errors.NoChanges.
// FixTree starts its own transaction.
func (qs *TreeQuerySet[E]) FixTree() error {
	var base = qs.Base()
	var info = base.Peek()
	if len(info.Where) > 0 || len(info.GroupBy) > 0 || len(info.Having) > 0 || len(info.Unions) > 0 {
		return errors.ValueError.Wrap("FixTree requires an unfiltered tree queryset")
	}
	if !queries.IsCommitContext(base.Context()) {
		return nil
	}

	if base.Compiler().InTransaction() {
		return errors.ValueError.Wrap("FixTree requires a queryset outside an active transaction")
	}

	var model = base.Meta().Model().(E)
	base = queries.Objects(model, base.Compiler().DatabaseName()).WithContext(base.Context())
	var transaction, err = base.StartTransaction(base.Context())
	if err != nil {
		return errors.Wrap(err, "failed to start transaction")
	}
	defer transaction.Rollback(base.Context())

	if err = qs.fixTree(base); err != nil {
		return err
	}
	return transaction.Commit(base.Context())
}

type fixedTreeNode[E Model] struct {
	node      E
	parent    E
	hasParent bool
	path      string
	depth     int64
	numchild  int64
}

type changedTreeNode[E Model] struct {
	node        E
	parent      E
	extraFields []string
}

func (qs *TreeQuerySet[E]) fixTree(base *queries.QuerySet[E]) error {
	// Scan and lock in primary-key order (then sort by Path in Go below).
	// On InnoDB/Postgres this avoids a secondary-index scan + bookmark lookups while
	// keeping deterministic lock order. It also avoids an upstream go-mysql-server
	// (mysql_local) bug where TableData.copy() shallow-copies secondaryIndexStorage
	// and deleteRowFromIndexes() mutates primaryRowLocation in place during a rolled-back
	// multi-row UPDATE, leaving the secondary Path index pointing at the wrong row.
	var pkName = base.Meta().PrimaryKey().Name()
	base = base.Limit(0).OrderBy(pkName).ExplicitSave()
	var reader = base
	switch base.DB().Driver().(type) {
	case *drivers.DriverPostgres, *drivers.DriverMySQL, *drivers.DriverMariaDB:
		reader = reader.ForUpdate()
	}
	var count, rows, err = reader.IterAll()
	if err != nil {
		return errors.Wrap(err, "failed to get all nodes")
	}
	var nodes = make([]E, 0, count)
	for row, err := range rows {
		if err != nil {
			return errors.Wrap(err, "failed to read node")
		}
		nodes = append(nodes, row.Object)
	}
	if len(nodes) == 0 {
		return nil
	}

	slices.SortFunc(nodes, func(a, b E) int {
		return strings.Compare(a.TreeNodeObject().Path, b.TreeNodeObject().Path)
	})

	var planned = make([]fixedTreeNode[E], len(nodes))
	var root = fixedTreeNode[E]{depth: -1}
	var byPath = make(map[string]*fixedTreeNode[E], len(nodes)+1)
	byPath[""] = &root
	for i, node := range nodes {
		var path = node.TreeNodeObject().Path
		if _, err := qs.pathConfig.lastPathNumber(path); err != nil {
			return errors.Wrapf(err, "invalid node path %q", path)
		}
		if _, exists := byPath[path]; exists {
			return errors.ValueError.Wrapf("duplicate node path %q", path)
		}
		var parentPath, err = qs.pathConfig.ancestorPath(path, 1)
		if err != nil {
			return err
		}
		var parent = byPath[parentPath]
		if parent == nil {
			return errors.ValueError.Wrapf("node path %q has no parent at %q", path, parentPath)
		}
		if parent.numchild >= qs.pathConfig.maxPathNumber {
			return errors.Wrapf(ErrTooManyAncestors, "too many children at path %q", parentPath)
		}

		planned[i] = fixedTreeNode[E]{
			node:      node,
			parent:    parent.node,
			hasParent: parent != &root,
			path:      parent.path + qs.pathConfig.buildPathPart(parent.numchild),
			depth:     parent.depth + 1,
		}
		byPath[path] = &planned[i]
		parent.numchild++
	}

	var moved = make([]any, 0)
	var changed = make([]changedTreeNode[E], 0)
	for i, fix := range planned {
		var node = nodes[i]
		var n = node.TreeNodeObject()
		var structChanged = n.Path != fix.path || n.Depth != fix.depth || n.Numchild != fix.numchild
		if n.Path != fix.path {
			moved = append(moved, attrs.PrimaryKey(base.Context(), node))
		}
		n.Path, n.Depth, n.Numchild = fix.path, fix.depth, fix.numchild
		if fix.hasParent {
			n._parent = fix.parent
		} else {
			n._parent = nil
		}

		var nodeCtx = ContextWithParent(contextWithFixTree(base.Context()), fix.parent)
		var extraFields []string

		var parentArg attrs.Definer
		if fix.hasParent {
			parentArg = fix.parent
		}
		FixTreeNodeEmbedders.Register(node)
		for _, fn := range FixTreeNodeEmbedders.Collect(node) {
			fields, hookErr := fn(nodeCtx, node, parentArg)
			if hookErr != nil {
				return hookErr
			}
			extraFields = append(extraFields, fields...)
		}

		if hook, ok := any(node).(ActsOnFixTree); ok {
			fields, hookErr := hook.FixTreeNode(nodeCtx)
			if hookErr != nil {
				return hookErr
			}
			extraFields = append(extraFields, fields...)
		}

		if !structChanged && len(extraFields) == 0 {
			continue
		}
		changed = append(changed, changedTreeNode[E]{
			node:        node,
			parent:      fix.parent,
			extraFields: extraFields,
		})
	}
	if len(changed) == 0 {
		return errors.NoChanges.Wrapf("no changes found in tree structure for %d nodes", len(nodes))
	}

	// Temporarily prefix changed paths so they cannot collide with their final paths.
	// The prefix is outside every supported alphabet.
	// Filter by primary key rather than Path so updates hit the clustered PK index and
	// avoid the go-mysql-server secondary-index rollback corruption noted above.
	const batchSize = 100
	var pkInLookup = pkName + "__in"
	for pks := range slices.Chunk(moved, batchSize) {
		var updated, err = base.Select("Path").Filter(pkInLookup, pks).
			BulkUpdate(expr.As("Path", expr.CONCAT(expr.V("~"), expr.Field("Path"))))
		if err != nil {
			return errors.Wrap(err, "failed to prefix paths")
		}
		if updated != int64(len(pks)) {
			return errors.NoChanges.Wrap("node paths changed during tree repair")
		}
	}

	// Use one update per node so the affected-row count is reliable across drivers.
	var fixCtx = contextWithFixTree(base.Context())
	var baseUpdates = base.Select("Path", "Depth", "Numchild")
	for _, entry := range changed {
		var updates = baseUpdates
		if len(entry.extraFields) > 0 {
			var fields = make([]any, 0, 3+len(entry.extraFields))
			fields = append(fields, "Path", "Depth", "Numchild")
			var seen = map[string]struct{}{
				"Path":     {},
				"Depth":    {},
				"Numchild": {},
			}
			for _, f := range entry.extraFields {
				if f == "" {
					continue
				}
				if _, ok := seen[f]; ok {
					continue
				}
				seen[f] = struct{}{}
				fields = append(fields, f)
			}
			updates = base.Select(fields...)
		}
		var updated, err = updates.WithContext(ContextWithParent(fixCtx, entry.parent)).BulkUpdate(entry.node)
		if err != nil {
			return errors.Wrap(err, "failed to update nodes")
		}
		if updated != 1 {
			return errors.NoChanges.Wrap("nodes changed during tree repair")
		}
	}
	return nil
}
