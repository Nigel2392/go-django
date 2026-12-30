package logger_test

import (
	"context"
	"log/slog"
	"sync/atomic"
	"testing"

	"github.com/Nigel2392/go-django/src/core/logger"
)

type countingHandler struct {
	level slog.Level
	count *atomic.Int64
}

func (c *countingHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= c.level
}

func (c *countingHandler) Handle(_ context.Context, _ slog.Record) error {
	c.count.Add(1)
	return nil
}

func (c *countingHandler) WithAttrs(_ []slog.Attr) slog.Handler { return c }
func (c *countingHandler) WithGroup(_ string) slog.Handler      { return c }

type countingWriter struct {
	writes atomic.Int64
	bytes  atomic.Int64
}

func (w *countingWriter) Write(p []byte) (int, error) {
	w.writes.Add(1)
	w.bytes.Add(int64(len(p)))
	return len(p), nil
}

func BenchmarkDisabledDebug(b *testing.B) {
	var cnt atomic.Int64
	log := logger.New(&countingHandler{level: slog.LevelDebug, count: &cnt}, logger.WithLevel(logger.INF))
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		log.Debug(ctx, "disabled message")
	}
}

func BenchmarkDisabledDebugf(b *testing.B) {
	var cnt atomic.Int64
	log := logger.New(&countingHandler{level: slog.LevelDebug, count: &cnt}, logger.WithLevel(logger.INF))
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		log.Debugf(ctx, "disabled %d %s", i, "msg")
	}
}

func BenchmarkGlobalDisabledDebugf(b *testing.B) {
	prev := logger.Default()
	b.Cleanup(func() { logger.Setup(prev) })

	var cnt atomic.Int64
	logger.SetupSlog(&countingHandler{level: slog.LevelDebug, count: &cnt}, logger.WithLevel(logger.INF))
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		logger.Debugf(ctx, "disabled %d", i)
	}
}

func BenchmarkEnabledCounterHandler(b *testing.B) {
	var cnt atomic.Int64
	log := logger.New(&countingHandler{level: slog.LevelDebug, count: &cnt}, logger.WithLevel(logger.INF))
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		log.Info(ctx, "hello world")
	}
	if cnt.Load() != int64(b.N) {
		b.Fatalf("count = %d, want %d", cnt.Load(), b.N)
	}
}

func BenchmarkEnabledGlobalCounterHandler(b *testing.B) {
	prev := logger.Default()
	b.Cleanup(func() { logger.Setup(prev) })

	var cnt atomic.Int64
	logger.SetupSlog(&countingHandler{level: slog.LevelDebug, count: &cnt}, logger.WithLevel(logger.INF))
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		logger.Info(ctx, "hello world")
	}
	if cnt.Load() != int64(b.N) {
		b.Fatalf("count = %d, want %d", cnt.Load(), b.N)
	}
}

func BenchmarkEnabledWithAttrs(b *testing.B) {
	var cnt atomic.Int64
	log := logger.New(&countingHandler{level: slog.LevelDebug, count: &cnt}, logger.WithLevel(logger.INF)).
		NameSpace("shop").
		With("order_id", "ORD-123", "provider", "paynl")
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		log.Info(ctx, "order updated")
	}
	if cnt.Load() != int64(b.N) {
		b.Fatalf("count = %d, want %d", cnt.Load(), b.N)
	}
}

func BenchmarkNamespaceHierarchy(b *testing.B) {
	var cnt atomic.Int64
	root := logger.New(
		&countingHandler{level: slog.LevelDebug, count: &cnt},
		logger.WithLevel(logger.WRN),
		logger.WithPrefix("django"),
		logger.WithNamespaceLevel("shop", logger.INF),
		logger.WithNamespaceLevel("shop / payments", logger.DBG),
	)
	payLog := root.NameSpace("shop").NameSpace("payments")
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		payLog.Debug(ctx, "payment tick")
	}
	if cnt.Load() != int64(b.N) {
		b.Fatalf("count = %d, want %d", cnt.Load(), b.N)
	}
}

func BenchmarkNamespaceHandlerFanOut(b *testing.B) {
	var rootCnt, shopCnt, payCnt atomic.Int64
	root := logger.New(
		&countingHandler{level: slog.LevelDebug, count: &rootCnt},
		logger.WithLevel(logger.INF),
		logger.WithPrefix("django"),
		logger.WithNamespaceHandler("shop", &countingHandler{level: slog.LevelDebug, count: &shopCnt}),
		logger.WithNamespaceHandler("shop / payments", &countingHandler{level: slog.LevelDebug, count: &payCnt}),
	)
	payLog := root.NameSpace("shop").NameSpace("payments")
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		payLog.Info(ctx, "payment settled")
	}
	if rootCnt.Load() != int64(b.N) || shopCnt.Load() != int64(b.N) || payCnt.Load() != int64(b.N) {
		b.Fatalf("counts = (%d, %d, %d), want %d each", rootCnt.Load(), shopCnt.Load(), payCnt.Load(), b.N)
	}
}

func BenchmarkConsoleHandlerCountingWriter(b *testing.B) {
	w := &countingWriter{}
	log := &logger.Logger{
		Level:       logger.INF,
		Prefix:      "django",
		OutputTime:  true,
		OutputDebug: w,
		OutputInfo:  w,
		OutputWarn:  w,
		OutputError: w,
	}
	shopLog := log.NameSpace("shop").With("order_id", "ORD-123")
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		shopLog.Info(ctx, "order created")
	}
	if w.writes.Load() != int64(b.N) {
		b.Fatalf("writes = %d, want %d", w.writes.Load(), b.N)
	}
}

func BenchmarkParallelEnabled(b *testing.B) {
	var cnt atomic.Int64
	root := logger.New(
		&countingHandler{level: slog.LevelDebug, count: &cnt},
		logger.WithLevel(logger.INF),
		logger.WithPrefix("django"),
		logger.WithNamespaceHandler("shop", &countingHandler{level: slog.LevelDebug, count: &cnt}),
	)
	shopLog := root.NameSpace("shop").With("service", "checkout")
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			shopLog.Info(ctx, "parallel event")
		}
	})
}

func BenchmarkNameSpaceLookup(b *testing.B) {
	var cnt atomic.Int64
	root := logger.New(&countingHandler{level: slog.LevelDebug, count: &cnt}, logger.WithPrefix("django"))
	_ = root.NameSpace("shop").NameSpace("payments")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = root.NameSpace("shop").NameSpace("payments")
	}
}

func BenchmarkFromContextDirect(b *testing.B) {
	var cnt atomic.Int64
	root := logger.New(&countingHandler{level: slog.LevelDebug, count: &cnt}, logger.WithPrefix("django"))
	ctx := logger.IntoContext(context.Background(), root.NameSpace("shop"))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		logger.Ctx(ctx).Info(ctx, "scoped event")
	}
	if cnt.Load() != int64(b.N) {
		b.Fatalf("count = %d, want %d", cnt.Load(), b.N)
	}
}
