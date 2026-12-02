package mixins

import (
	"errors"
	"fmt"
	"iter"
	"reflect"
	"strings"

	"github.com/Nigel2392/versatile/embedders"
)

type Definer[T any] interface {
	Mixins() []T
}

func NillSeq[K any](yield func(K) bool) {}

func DefaultMixins[IN, OUT any](obj IN, depth int) iter.Seq[OUT] {
	if mixin, ok := any(obj).(Definer[OUT]); ok {
		return func(yield func(OUT) bool) {
			for _, m := range mixin.Mixins() {
				if !yield(m) {
					return
				}
			}
		}
	}
	return NillSeq
}

type MixinList[T any] []T

func (m *MixinList[T]) Add(mixin T) {
	*m = append(*m, mixin)
}

var EmbedderRegistry = embedders.Registry[func(*MixinList[any])](
	embedders.NamesFunc(func(t reflect.Type) []string {
		name := strings.SplitN(t.Name(), "[", 2)[0]
		return []string{fmt.Sprintf("Bind%sAsMixin", name)}
	}),
	embedders.OnlyDirectEmbedders(true),
	embedders.Arg(false, reflect.TypeFor[*MixinList[any]]()),
	embedders.EmbedValue(true, embedders.Ascend[any](1)),
)

func EmbeddedMixins[IN, OUT any](obj IN, depth int) iter.Seq[OUT] {

	mixin, ok := any(obj).(Definer[OUT])
	if !ok && EmbedderRegistry.Count(obj) == 0 {
		return NillSeq
	}

	var l = make(MixinList[OUT], 0)
	var err = EmbedderRegistry.Call(obj, &l)
	if err != nil {
		panic(fmt.Errorf("error during mixins registry all: %w", err))
	}

	if ok {
		l = append(l, mixin.Mixins()...)
	}

	return func(yield func(OUT) bool) {
		for _, m := range l {
			if !yield(m) {
				return
			}
		}
	}

}

func Mixins[IN, OUT any](obj IN, topDown bool) iter.Seq2[OUT, int] {
	return func(yield func(OUT, int) bool) {
		iterMixins(yield, obj, topDown, 0, DefaultMixins)
	}
}

func MixinsFunc[IN, OUT any](obj IN, topDown bool, fn func(obj IN, depth int) iter.Seq[OUT]) iter.Seq2[OUT, int] {
	return func(yield func(OUT, int) bool) {
		iterMixins(yield, obj, topDown, 0, fn)
	}
}

func iterMixins[IN, OUT any](yield func(OUT, int) bool, obj IN, topDown bool, depth int, fn func(obj IN, depth int) iter.Seq[OUT]) bool {
	_out, ok := any(obj).(OUT)
	if ok && topDown && !yield(_out, depth) {
		return false
	}
	if fn == nil {
		panic("cannot get mixins, provided function is nil")
	}
	for m := range fn(obj, depth) {
		_m, _ok := any(m).(IN)
		if _ok {
			if !iterMixins(yield, _m, topDown, depth+1, fn) {
				return false
			}
		} else {
			if !yield(m, depth+1) {
				return false
			}
		}
	}
	if ok && !topDown && !yield(_out, depth) {
		return false
	}
	return true
}

type MixinTree[T any] struct {
	Root  T
	Nodes []*MixinTree[T]
}

var ErrStopTreeIter = errors.New("stop tree iteration")

func BuildMixinTree[T any](obj T) *MixinTree[T] {
	return BuildMixinTreeFunc(obj, DefaultMixins)
}

func BuildMixinTreeFunc[T any](obj T, fn func(obj T, depth int) iter.Seq[T]) *MixinTree[T] {
	return buildMixinTreeFunc(obj, 0, fn)
}

func buildMixinTreeFunc[T any](obj T, depth int, fn func(obj T, depth int) iter.Seq[T]) *MixinTree[T] {
	var tree = &MixinTree[T]{
		Root: obj,
	}
	if fn != nil {
		var mixins = fn(obj, depth)
		tree.Nodes = make([]*MixinTree[T], 0)
		for m := range mixins {
			tree.Nodes = append(tree.Nodes, buildMixinTreeFunc(m, depth+1, fn))
		}
	}
	return tree
}

func (t *MixinTree[T]) Iter(topDown bool) iter.Seq2[*MixinTree[T], int] {
	return func(yield func(*MixinTree[T], int) bool) {
		t.ForEach(topDown, func(node *MixinTree[T], depth int) error {
			if !yield(node, depth) {
				return ErrStopTreeIter
			}
			return nil
		})
	}
}

func (t *MixinTree[T]) ForEach(topDown bool, fn func(node *MixinTree[T], depth int) error) error {
	var treeErr error
	if topDown {
		if err := fn(t, 0); err != nil {
			treeErr = err
			goto checkTreeErr
		}
	}
	for _, child := range t.Nodes {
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

func (t *MixinTree[T]) forEach(topDown bool, fn func(*MixinTree[T], int) error, depth int) (bool, error) {
	if topDown {
		if err := fn(t, depth); err != nil {
			return false, err
		}
	}
	for _, child := range t.Nodes {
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
