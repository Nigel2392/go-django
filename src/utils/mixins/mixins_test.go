package mixins

import (
	"fmt"
	"testing"
)

type DepthObj interface {
	GetDepth() int
}

type TestMixinObj struct {
	Depth int
	Objs  []DepthObj
}

func (t *TestMixinObj) GetDepth() int {
	return t.Depth
}

func (t *TestMixinObj) Mixins() []DepthObj {
	return t.Objs
}

type TestMixin TestMixinObj

func (t *TestMixin) GetDepth() int {
	return t.Depth
}

func (t *TestMixin) Mixins() []DepthObj {
	return t.Objs
}

type RootObj TestMixinObj

func (r *RootObj) GetDepth() int {
	return r.Depth
}

func (r *RootObj) Mixins() []DepthObj {
	return r.Objs
}

type mixinTest struct {
	tree         DepthObj
	expected     []int
	topDown      bool
	useTreeDepth bool
}

var mixinTests = []mixinTest{
	{
		tree: &RootObj{
			Depth: 0,
			Objs: []DepthObj{
				&TestMixinObj{
					Depth: 1,
					Objs: []DepthObj{
						&TestMixin{
							Depth: 2,
							Objs: []DepthObj{
								&TestMixinObj{
									Depth: 3,
									Objs:  []DepthObj{},
								},
								&TestMixinObj{
									Depth: 3,
									Objs:  []DepthObj{},
								},
								&TestMixinObj{
									Depth: 3,
									Objs:  []DepthObj{},
								},
							},
						},
						&TestMixin{
							Depth: 2,
							Objs: []DepthObj{
								&TestMixin{
									Depth: 3,
									Objs:  []DepthObj{},
								},
								&TestMixin{
									Depth: 3,
									Objs:  []DepthObj{},
								},
							},
						},
					},
				},
			},
		},
		expected: []int{
			0,
			1,
			2, 3, 3, 3,
			2, 3, 3,
		},
		topDown: true,
	},
	{
		tree: &RootObj{
			Depth: 0,
			Objs: []DepthObj{
				&TestMixinObj{
					Depth: 1,
					Objs: []DepthObj{
						&TestMixin{
							Depth: 2,
							Objs: []DepthObj{
								&TestMixinObj{
									Depth: 3,
									Objs:  []DepthObj{},
								},
								&TestMixinObj{
									Depth: 3,
									Objs:  []DepthObj{},
								},
								&TestMixinObj{
									Depth: 3,
									Objs:  []DepthObj{},
								},
							},
						},
						&TestMixin{
							Depth: 2,
							Objs: []DepthObj{
								&TestMixin{
									Depth: 3,
									Objs:  []DepthObj{},
								},
								&TestMixin{
									Depth: 3,
									Objs:  []DepthObj{},
								},
							},
						},
					},
				},
				&TestMixinObj{
					Depth: 1,
					Objs: []DepthObj{
						&TestMixin{
							Depth: 2,
							Objs: []DepthObj{
								&TestMixinObj{
									Depth: 3,
									Objs: []DepthObj{
										&TestMixinObj{
											Depth: 4,
											Objs: []DepthObj{
												&TestMixin{
													Depth: 5,
													Objs: []DepthObj{
														&TestMixinObj{
															Depth: 6,
															Objs:  []DepthObj{},
														},
														&TestMixinObj{
															Depth: 6,
															Objs:  []DepthObj{},
														},
														&TestMixinObj{
															Depth: 6,
															Objs:  []DepthObj{},
														},
													},
												},
												&TestMixin{
													Depth: 5,
													Objs: []DepthObj{
														&TestMixin{
															Depth: 6,
															Objs:  []DepthObj{},
														},
														&TestMixin{
															Depth: 6,
															Objs:  []DepthObj{},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		expected: []int{
			3, 3, 3, 2,
			3, 3, 2,
			1,
			6, 6, 6, 5,
			6, 6, 5,
			4,
			3,
			2,
			1,
			0,
		},
		topDown: false,
	},
	{
		tree: &RootObj{
			Depth: 0,
			Objs: []DepthObj{
				&TestMixinObj{
					Depth: 1,
					Objs: []DepthObj{
						&TestMixin{
							Depth: 2,
							Objs: []DepthObj{
								&TestMixinObj{
									Depth: 3,
									Objs:  []DepthObj{},
								},
								&TestMixinObj{
									Depth: 3,
									Objs:  []DepthObj{},
								},
								&TestMixinObj{
									Depth: 3,
									Objs:  []DepthObj{},
								},
							},
						},
						&TestMixin{
							Depth: 2,
							Objs: []DepthObj{
								&TestMixin{
									Depth: 3,
									Objs:  []DepthObj{},
								},
								&TestMixin{
									Depth: 3,
									Objs:  []DepthObj{},
								},
							},
						},
					},
				},
			},
		},
		expected: []int{
			0,
			1,
			2, 3, 3, 3,
			2, 3, 3,
		},
		topDown:      true,
		useTreeDepth: true,
	},
	{
		tree: &RootObj{
			Depth: 0,
			Objs: []DepthObj{
				&TestMixinObj{
					Depth: 1,
					Objs: []DepthObj{
						&TestMixin{
							Depth: 2,
							Objs: []DepthObj{
								&TestMixinObj{
									Depth: 3,
									Objs:  []DepthObj{},
								},
								&TestMixinObj{
									Depth: 3,
									Objs:  []DepthObj{},
								},
								&TestMixinObj{
									Depth: 3,
									Objs:  []DepthObj{},
								},
							},
						},
						&TestMixin{
							Depth: 2,
							Objs: []DepthObj{
								&TestMixin{
									Depth: 3,
									Objs:  []DepthObj{},
								},
								&TestMixin{
									Depth: 3,
									Objs:  []DepthObj{},
								},
							},
						},
					},
				},
				&TestMixinObj{
					Depth: 1,
					Objs: []DepthObj{
						&TestMixin{
							Depth: 2,
							Objs: []DepthObj{
								&TestMixinObj{
									Depth: 3,
									Objs: []DepthObj{
										&TestMixinObj{
											Depth: 4,
											Objs: []DepthObj{
												&TestMixin{
													Depth: 5,
													Objs: []DepthObj{
														&TestMixinObj{
															Depth: 6,
															Objs:  []DepthObj{},
														},
														&TestMixinObj{
															Depth: 6,
															Objs:  []DepthObj{},
														},
														&TestMixinObj{
															Depth: 6,
															Objs:  []DepthObj{},
														},
													},
												},
												&TestMixin{
													Depth: 5,
													Objs: []DepthObj{
														&TestMixin{
															Depth: 6,
															Objs:  []DepthObj{},
														},
														&TestMixin{
															Depth: 6,
															Objs:  []DepthObj{},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		expected: []int{
			3, 3, 3, 2,
			3, 3, 2,
			1,
			6, 6, 6, 5,
			6, 6, 5,
			4,
			3,
			2,
			1,
			0,
		},
		useTreeDepth: true,
		topDown:      false,
	},
}

func TestMixinTree(t *testing.T) {
	for i, test := range mixinTests {
		t.Run(fmt.Sprintf("BuildTree-%d", i), func(t *testing.T) {
			var tree = BuildMixinTree(test.tree)
			var got []int
			var err = tree.ForEach(test.topDown, func(t *MixinTree[DepthObj], depth int) error {
				if test.useTreeDepth {
					depth = t.Root.GetDepth()
				}
				got = append(got, depth)
				return nil
			})
			if err != nil {
				t.Errorf("Test %d: unexpected error: %v", i, err)
				return
			}

			if len(got) != len(test.expected) {
				t.Errorf("Test %d: expected length %d, got %d: %v != %v", i, len(test.expected), len(got), test.expected, got)
				return
			}

			for j := range got {
				if got[j] != test.expected[j] {
					t.Errorf("Test %d: at index %d, expected %d, got %d", i, j, test.expected[j], got[j])
				}
			}
		})
	}

	for i, test := range mixinTests {
		t.Run(fmt.Sprintf("BuildTree-%d", i), func(t *testing.T) {
			var got []int
			for mixin, depth := range Mixins[DepthObj, DepthObj](test.tree, test.topDown) {
				_ = mixin
				if test.useTreeDepth {
					depth = mixin.GetDepth()
				}
				got = append(got, depth)
			}

			if len(got) != len(test.expected) {
				t.Errorf("Test %d: expected length %d, got %d: %v != %v", i, len(test.expected), len(got), test.expected, got)
				return
			}

			for j := range got {
				if got[j] != test.expected[j] {
					t.Errorf("Test %d: at index %d, expected %d, got %d", i, j, test.expected[j], got[j])
				}
			}
		})
	}
}

type mixin1 struct{}

func (m *mixin1) Bindmixin1AsMixin(_map *MixinList[any], parent any) {
	_map.Add(m)
}

type mixin2 struct{}

func (m *mixin2) Bindmixin2AsMixin(_map *MixinList[any], parent any) {
	_map.Add(m)
}

type mixinFAKE struct{}

func (m *mixinFAKE) BindWRONGNAMEAsMixin(_map *MixinList[any], parent any) {
	_map.Add(m)
}

type rootObj1Mixin struct {
	mixin1
}

type rootObj2Mixins struct {
	mixin1
	mixin2
}

type rootObj3Mixins struct {
	rootObj1Mixin
	mixin1
	mixin2
}

type rootObj2MixinsFake struct {
	*rootObj1Mixin
	mixinFAKE
	mixin1
	mixin2
}

type rootObj5Mixins struct {
	rootObj3Mixins
	mixin1
	*rootObj1Mixin
	mixin2
	mixinFAKE
}

func TestMixinRegistry(t *testing.T) {
	EmbedderRegistry.Register(rootObj1Mixin{})
	EmbedderRegistry.Register(rootObj2Mixins{})
	EmbedderRegistry.Register(rootObj3Mixins{})
	EmbedderRegistry.Register(rootObj2MixinsFake{})
	EmbedderRegistry.Register(rootObj5Mixins{})

	type test struct {
		expected int
		obj      any
	}

	var tests = []test{
		{expected: 1, obj: &rootObj1Mixin{}},
		{expected: 2, obj: &rootObj2Mixins{}},
		{expected: 3, obj: &rootObj3Mixins{}},
		{expected: 2, obj: &rootObj2MixinsFake{}},
		{expected: 5, obj: &rootObj5Mixins{}},
	}

	for _, test := range tests {
		if count := EmbedderRegistry.Count(test.obj); count != test.expected {
			t.Errorf("expected %d mixins for %T, got %d", test.expected, test.obj, count)
			continue
		}

		m := new(make(MixinList[any], 0))
		err := EmbedderRegistry.Call(test.obj, m)
		if err != nil {
			t.Errorf("mixin error for %T: %v", test.obj, err)
			continue
		}

		if count := len(*m); count != test.expected {
			t.Errorf("expected %d mixins in map for %T, got %d: %v", test.expected, test.obj, count, *m)
			continue
		}

		m = new(make(MixinList[any], 0))
		t.Logf("checking mixins for %T", test.obj)
		for mixin, depth := range MixinsFunc[any, any](test.obj, true, EmbeddedMixins) {
			if depth == 0 {
				continue // skip root
			}

			t.Logf("mixin %T at depth %d", mixin, depth)
			m.Add(mixin)
		}

		if count := len(*m); count != test.expected {
			t.Errorf("expected %d mixins in map for %T, got %d: %v", test.expected, test.obj, count, *m)
			continue
		}
	}
}
