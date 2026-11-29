package treenode

import (
	"slices"
	"strings"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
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

type fixedTreeNode struct {
	path     string
	depth    int64
	numchild int64
}

func (qs *TreeQuerySet[E]) fixTree(base *queries.QuerySet[E]) error {
	base = base.Limit(0).OrderBy("Path").ExplicitSave()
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

	var planned = make([]fixedTreeNode, len(nodes))
	var root = fixedTreeNode{depth: -1}
	var byPath = make(map[string]*fixedTreeNode, len(nodes)+1)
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

		planned[i] = fixedTreeNode{
			path:  parent.path + qs.pathConfig.buildPathPart(parent.numchild),
			depth: parent.depth + 1,
		}
		byPath[path] = &planned[i]
		parent.numchild++
	}

	var moved = make([]string, 0)
	var changed = make([]E, 0)
	for i, fix := range planned {
		var node = nodes[i]
		var n = node.TreeNodeObject()
		if n.Path == fix.path && n.Depth == fix.depth && n.Numchild == fix.numchild {
			continue
		}
		if n.Path != fix.path {
			moved = append(moved, n.Path)
		}
		n.Path, n.Depth, n.Numchild = fix.path, fix.depth, fix.numchild
		changed = append(changed, node)
	}
	if len(changed) == 0 {
		return errors.NoChanges.Wrapf("no changes found in tree structure for %d nodes", len(nodes))
	}

	// Temporarily prefix changed paths so they cannot collide with their final paths.
	// The prefix is outside every supported alphabet.
	const batchSize = 100
	for paths := range slices.Chunk(moved, batchSize) {
		var updated, err = base.Select("Path").Filter("Path__in", paths).
			BulkUpdate(expr.As("Path", expr.CONCAT(expr.V("~"), expr.Field("Path"))))
		if err != nil {
			return errors.Wrap(err, "failed to prefix paths")
		}
		if updated != int64(len(paths)) {
			return errors.NoChanges.Wrap("node paths changed during tree repair")
		}
	}

	// Use one update per node so the affected-row count is reliable across drivers.
	var updates = base.Select("Path", "Depth", "Numchild")
	for _, node := range changed {
		var updated, err = updates.BulkUpdate(node)
		if err != nil {
			return errors.Wrap(err, "failed to update nodes")
		}
		if updated != 1 {
			return errors.NoChanges.Wrap("nodes changed during tree repair")
		}
	}
	return nil
}
