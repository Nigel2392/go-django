package models

import (
	"context"
	"reflect"
	"sync/atomic"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-signals"
)

type ModelSignalFlag uint

func (f *ModelSignalFlag) set(flag ModelSignalFlag) {
	*f |= flag
}

func (f ModelSignalFlag) True(flag ModelSignalFlag) bool {
	return f&flag == flag
}

const (
	ModelSignalFlagNone ModelSignalFlag = 0
	FlagModelReset      ModelSignalFlag = 1 << iota
	FlagModelSetup
	FlagProxySetup
	FlagProxyChanged
	FlagFieldChanged
	FlagFieldReset
)

type ModelChangeSignal struct {
	Next        *ModelChangeSignal
	Flags       ModelSignalFlag
	Model       *Model
	Object      attrs.Definer
	Field       attrs.Field
	StructField *reflect.StructField
}

type ModelSignalInfo struct {
	Flags ModelSignalFlag
	Data  map[string]any
}

type ModelSignal struct {
	SignalInfo ModelSignalInfo
	Model      *Model
	Object     attrs.Definer
}

// trackedModelSignal counts external listeners on SIGNAL_MODEL_SETUP so Setup can skip dispatch when none exist.
type trackedModelSignal struct {
	raw   signals.Signal[ModelSignal]
	count atomic.Int64
}

func (s *trackedModelSignal) Name() string { return s.raw.Name() }

func (s *trackedModelSignal) Send(ctx context.Context, data ModelSignal) error {
	return s.raw.Send(ctx, data)
}

func (s *trackedModelSignal) Connect(ctx context.Context, recv ...signals.Receiver[ModelSignal]) error {
	if err := s.raw.Connect(ctx, recv...); err != nil {
		return err
	}
	s.count.Add(int64(len(recv)))
	return nil
}

func (s *trackedModelSignal) Disconnect(ctx context.Context, recv ...signals.Receiver[ModelSignal]) error {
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

func (s *trackedModelSignal) Listen(ctx context.Context, fn func(context.Context, signals.Signal[ModelSignal], ModelSignal) error) (signals.Receiver[ModelSignal], error) {
	recv, err := s.raw.Listen(ctx, fn)
	if err == nil {
		s.count.Add(1)
	}
	return recv, err
}

func (s *trackedModelSignal) Clear(ctx context.Context) error {
	if err := s.raw.Clear(ctx); err != nil {
		return err
	}
	s.count.Store(0)
	return nil
}

var (
	model_signal_pool = signals.NewPool[ModelSignal]()

	rawSignalModelSetup = model_signal_pool.Get("models.Model.setup")
	setupSignalTracker  = &trackedModelSignal{raw: rawSignalModelSetup}

	SIGNAL_MODEL_SETUP signals.Signal[ModelSignal] = setupSignalTracker
	_, _                                           = rawSignalModelSetup.Listen(context.Background(), func(ctx context.Context, s signals.Signal[ModelSignal], ms ModelSignal) error {
		return queries.SignalModelInit.Send(ctx, queries.ModelSignal{
			Context:  ctx,
			Instance: ms.Object,
		})
	})
)

// hasModelSetupListeners reports whether SIGNAL_MODEL_SETUP or queries.SignalModelInit has any active listeners.
func hasModelSetupListeners() bool {
	return setupSignalTracker.count.Load() > 0 || queries.HasModelInitListeners()
}
