package treenode

import (
	"errors"
	"iter"
	"slices"
)

var ErrStopTreeIter = errors.New("stop tree iteration")

type Tree[EMBEDDER Model] struct {
	Model    EMBEDDER
	Parent   *Tree[EMBEDDER]
	Children []*Tree[EMBEDDER]
}

// Tree builds an in-memory tree of the nodes matched by the queryset.
// The returned Tree is a virtual root node whose Children are the top-level
// nodes in the result set; its Model and Parent fields are zero.
//
// When orderBy is provided, sibling nodes are ordered by orderBy with Path
// as a tie-breaker. Otherwise, any existing queryset ordering is kept,
// defaulting to Path.
func (qs *TreeQuerySet[E]) Tree(orderBy ...string) (*Tree[E], error) {
	qs = qs.Clone()
	if len(orderBy) > 0 {
		var order = make([]string, 0, len(orderBy)+1)
		order = append(order, orderBy...)
		order = append(order, "Path")
		qs = qs.OrderBy(order...)
	} else if len(qs.Base().Peek().OrderBy) == 0 {
		qs = qs.OrderBy("Path")
	}

	count, nodeIter, err := qs.IterAll()
	if err != nil {
		return nil, err
	}

	var (
		root        = &Tree[E]{}
		nodes       = make([]*Tree[E], 0, count)
		nodesByPath = make(map[string]*Tree[E], count)
	)

	for row, err := range nodeIter {
		if err != nil {
			return nil, err
		}

		var treeNode = &Tree[E]{
			Model: row.Object,
		}

		var path = row.Object.TreeNodeObject().Path
		nodes = append(nodes, treeNode)
		nodesByPath[path] = treeNode
	}

	for _, treeNode := range nodes {
		var node = treeNode.Model.TreeNodeObject()
		var directParentPath, err = qs.pathConfig.ancestorPath(node.Path, 1)
		if err != nil {
			return nil, err
		}

		var parent *Tree[E]
		var parentPath = directParentPath
		for parentPath != "" {
			if p, ok := nodesByPath[parentPath]; ok {
				parent = p
				break
			}
			parentPath, err = qs.pathConfig.ancestorPath(parentPath, 1)
			if err != nil {
				return nil, err
			}
		}

		if parent == nil {
			root.Children = append(root.Children, treeNode)
			continue
		}

		if parentPath == directParentPath {
			node._parent = parent.Model
		}
		treeNode.Parent = parent
		parent.Children = append(parent.Children, treeNode)
	}

	return root, nil
}

// DescendantsIter returns a pre-order iterator over all descendant nodes of t.
// When inclusive is true, t itself is yielded first.
func (t *Tree[E]) DescendantsIter(inclusive ...bool) iter.Seq[*Tree[E]] {
	inc := len(inclusive) > 0 && inclusive[0]
	return func(yield func(*Tree[E]) bool) {
		if t == nil {
			return
		}
		_, _ = t.Walk(func(node *Tree[E], depth int) (bool, error) {
			if depth == 0 && !inc {
				return true, nil
			}
			if !yield(node) {
				return false, ErrStopTreeIter
			}
			return true, nil
		})
	}
}

// Descendants returns all descendant nodes of t in pre-order.
// When inclusive is true, t itself is included as the first element.
func (t *Tree[E]) Descendants(inclusive ...bool) []*Tree[E] {
	return slices.Collect(t.DescendantsIter(inclusive...))
}

func (t *Tree[E]) Walk(walk func(node *Tree[E], depth int) (deeper bool, err error)) (*Tree[E], error) {
	if t == nil {
		return nil, nil
	}

	// keep explicit stack of nodes
	// this way backtracking is easier
	type frame struct {
		children []*Tree[E]
		index    int
	}

	stack := []frame{{children: []*Tree[E]{t}}}

	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.index >= len(top.children) {
			stack = stack[:len(stack)-1]
			continue
		}

		child := top.children[top.index]
		top.index++

		deeper, err := walk(child, len(stack)-1)
		if err != nil {
			if errors.Is(err, ErrStopTreeIter) {
				return child, nil
			}
			return nil, err
		}

		if deeper && len(child.Children) > 0 {
			stack = append(stack, frame{children: child.Children})
		}
	}

	return nil, nil
}

func (t *Tree[E]) ForEach(topDown bool, fn func(node *Tree[E], depth int) error) error {
	var treeErr error
	if topDown {
		if err := fn(t, 0); err != nil {
			treeErr = err
			goto checkTreeErr
		}
	}
	for _, child := range t.Children {
		var c, err = child.forEach(topDown, fn, 1)
		if err != nil {
			treeErr = err
			goto checkTreeErr
		}
		if !c {
			treeErr = ErrStopTreeIter
			goto checkTreeErr
		}
	}
	if !topDown {
		if err := fn(t, 0); err != nil {
			treeErr = err
			goto checkTreeErr
		}
	}

checkTreeErr:
	if treeErr != nil && errors.Is(treeErr, ErrStopTreeIter) {
		return nil
	}

	return treeErr
}

func (t *Tree[E]) forEach(topDown bool, fn func(*Tree[E], int) error, depth int) (bool, error) {
	if topDown {
		if err := fn(t, depth); err != nil {
			return false, err
		}
	}
	for _, child := range t.Children {
		var c, err = child.forEach(topDown, fn, depth+1)
		if err != nil {
			return false, err
		}
		if !c {
			return false, nil
		}
	}
	if !topDown {
		if err := fn(t, depth); err != nil {
			return false, err
		}
	}
	return true, nil
}
