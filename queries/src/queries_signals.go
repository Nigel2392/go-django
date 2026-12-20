package queries

import (
	"context"
	"reflect"
	"sync"
	"sync/atomic"

	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/embedder"
	"github.com/Nigel2392/go-signals"
)

// Signals are used to notify when a model instance is saved or deleted.
type ModelSignal struct {
	Context  context.Context
	Instance attrs.Definer
	Using    QueryCompiler
}

// Signals are used to notify when a model instance is saved or deleted.
//
// Deprecated: SignalSave exists for historical compatibility
// please use [ModelSignal] instead.
type SignalSave = ModelSignal

// trackedSignal wraps a signals.Signal to track external listener registrations with a lock-free atomic counter.
type trackedSignal[T any] struct {
	raw   signals.Signal[T]
	count atomic.Int64
}

func (s *trackedSignal[T]) Name() string { return s.raw.Name() }

func (s *trackedSignal[T]) Send(ctx context.Context, data T) error {
	return s.raw.Send(ctx, data)
}

func (s *trackedSignal[T]) Connect(ctx context.Context, recv ...signals.Receiver[T]) error {
	if err := s.raw.Connect(ctx, recv...); err != nil {
		return err
	}
	s.count.Add(int64(len(recv)))
	return nil
}

func (s *trackedSignal[T]) Disconnect(ctx context.Context, recv ...signals.Receiver[T]) error {
	if err := s.raw.Disconnect(ctx, recv...); err != nil {
		return err
	}
	for range recv {
		if s.count.Add(-1) < 0 {
			s.count.Store(0)
		}
	}
	return nil
}

func (s *trackedSignal[T]) Listen(ctx context.Context, fn func(context.Context, signals.Signal[T], T) error) (signals.Receiver[T], error) {
	recv, err := s.raw.Listen(ctx, fn)
	if err == nil {
		s.count.Add(1)
	}
	return recv, err
}

func (s *trackedSignal[T]) Clear(ctx context.Context) error {
	if err := s.raw.Clear(ctx); err != nil {
		return err
	}
	s.count.Store(0)
	return nil
}

func (s *trackedSignal[T]) hasListeners() bool {
	return s.count.Load() > 0
}

var (
	queries = signals.NewPool[ModelSignal]()

	rawSignalModelInit     = queries.Get("queries.model.init")
	signalModelInitTracker = &trackedSignal[ModelSignal]{raw: rawSignalModelInit}

	// Signal to be executed when a model is setup.
	SignalModelInit signals.Signal[ModelSignal] = signalModelInitTracker

	// Signal to be executed before inserting / updating a model instance.
	SignalPreModelSave = queries.Get("queries.model.pre_save")

	// Signal to be executed after inserting / updating a model instance.
	SignalPostModelSave = queries.Get("queries.model.post_save")

	// Signal to be executed before inserting model instance.
	SignalPreModelCreate = queries.Get("queries.model.pre_create")

	// Signal to be executed after inserting a model instance.
	SignalPostModelCreate = queries.Get("queries.model.post_create")

	// Signal to be executed before updating a model instance.
	SignalPreModelUpdate = queries.Get("queries.model.pre_update")

	// Signal to be executed after updating a model instance.
	SignalPostModelUpdate = queries.Get("queries.model.post_update")

	// Signal to be executed before deleting a model instance.
	SignalPreModelDelete = queries.Get("queries.model.pre_delete")

	// Signal to be executed after deleting a model instance.
	SignalPostModelDelete = queries.Get("queries.model.post_delete")
)

// HasModelInitListeners reports whether any external or per-model listeners are attached to SignalModelInit.
func HasModelInitListeners() bool {
	return signalModelInitTracker.hasListeners() || modelSignals.initListeners.Load() > 0
}

func Listen(object attrs.Definer, signal signals.Signal[ModelSignal], fn func(ctx context.Context, s signals.Signal[ModelSignal], ms ModelSignal) error) (cancel func(context.Context)) {
	return modelSignals.listen(reflect.TypeOf(object), signal, fn)
}

var (
	modelSignals = new(modelSignalReg{
		models: make(map[reflect.Type]*signals.Pool[ModelSignal]),
	})

	_, _ = SignalPreModelSave.Listen(context.Background(), func(ctx context.Context, s signals.Signal[ModelSignal], ms ModelSignal) error {
		return embedder.PreSave.Bind(ctx, ms.Instance)
	})
	_, _ = SignalPostModelSave.Listen(context.Background(), func(ctx context.Context, s signals.Signal[ModelSignal], ms ModelSignal) error {
		return embedder.PostSave.Bind(ctx, ms.Instance)
	})

	_, _ = rawSignalModelInit.Listen(context.Background(), modelSignals.call)
	_, _ = SignalPreModelSave.Listen(context.Background(), modelSignals.call)
	_, _ = SignalPostModelSave.Listen(context.Background(), modelSignals.call)
	_, _ = SignalPreModelCreate.Listen(context.Background(), modelSignals.call)
	_, _ = SignalPostModelCreate.Listen(context.Background(), modelSignals.call)
	_, _ = SignalPreModelUpdate.Listen(context.Background(), modelSignals.call)
	_, _ = SignalPostModelUpdate.Listen(context.Background(), modelSignals.call)
	_, _ = SignalPreModelDelete.Listen(context.Background(), modelSignals.call)
	_, _ = SignalPostModelDelete.Listen(context.Background(), modelSignals.call)
)

type modelSignalReg struct {
	mu            sync.RWMutex
	models        map[reflect.Type]*signals.Pool[ModelSignal]
	initListeners atomic.Int64
}

func (m *modelSignalReg) listen(object reflect.Type, signal signals.Signal[ModelSignal], fn func(ctx context.Context, s signals.Signal[ModelSignal], ms ModelSignal) error) (cancel func(context.Context)) {
	m.mu.Lock()
	defer m.mu.Unlock()

	sigs, ok := m.models[object]
	if !ok {
		sigs = signals.NewPool[ModelSignal]()
		m.models[object] = sigs
	}

	isInit := signal.Name() == SignalModelInit.Name()
	sig := sigs.Get(signal.Name())
	recv, _ := sig.Listen(context.Background(), fn)
	if isInit {
		m.initListeners.Add(1)
	}

	var once sync.Once
	return func(ctx context.Context) {
		once.Do(func() {
			sig.Disconnect(ctx, recv)
			if isInit && m.initListeners.Add(-1) < 0 {
				m.initListeners.Store(0)
			}
		})
	}
}

func (m *modelSignalReg) call(ctx context.Context, s signals.Signal[ModelSignal], ms ModelSignal) error {
	object := reflect.TypeOf(ms.Instance)

	m.mu.RLock()
	sigs, ok := m.models[object]
	m.mu.RUnlock()

	if !ok {
		return nil
	}

	err := sigs.Send(ctx, s.Name(), ms)
	if err != nil && !errors.Is(err, signals.ErrSignalNotFound) {
		return err
	}

	return nil
}
