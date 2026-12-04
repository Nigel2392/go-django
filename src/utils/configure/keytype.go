package configure

type keyType[T any] struct {
	reg *registry
	key ConfigKey
}

func (r *keyType[T]) ConfigKey() ConfigKey {
	return r.key
}

func (r *keyType[T]) FindConfig(obj any) (v T, found bool) {
	return r.reg.FindConfig[T](r.key, obj)
}

func (r *keyType[T]) RegisterFinder(f func(object any) (T, bool)) {
	r.reg.registerFinder(r.key, f)
}
