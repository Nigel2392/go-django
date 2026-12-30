package logger

import (
	"context"
	"io"
	"log/slog"
	"os"
	"sync/atomic"
)

type (
	loggerContextKey struct{}
	attrsContextKey  struct{}
)

type attrContext struct {
	context.Context
	attrs []slog.Attr
}

func (a *attrContext) Value(key any) any {
	if key == (attrsContextKey{}) {
		return a.attrs
	}
	return a.Context.Value(key)
}

// ContextWithAttrs attaches pre-redacted structured slog attributes to ctx.
// Every log call passing the returned ctx (including logger.Info, logger.NameSpace(...),
// logger.Ctx(ctx), and slog.InfoContext) automatically includes these attributes without
// changing the logger's namespace.
func ContextWithAttrs(ctx context.Context, args ...any) context.Context {
	if len(args) == 0 {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	added := argsToAttrs(args)
	redactAttrsInPlace(ctx, added)
	if prev := ContextAttrs(ctx); len(prev) > 0 {
		merged := make([]slog.Attr, len(prev)+len(added))
		copy(merged, prev)
		copy(merged[len(prev):], added)
		return &attrContext{Context: ctx, attrs: merged}
	}
	return &attrContext{Context: ctx, attrs: added}
}

// ContextAttrs returns any structured attributes attached to ctx via ContextWithAttrs.
func ContextAttrs(ctx context.Context) []slog.Attr {
	if ctx == nil {
		return nil
	}
	if a, ok := ctx.(*attrContext); ok {
		return a.attrs
	}
	attrs, _ := ctx.Value(attrsContextKey{}).([]slog.Attr)
	return attrs
}

var globalLogger atomic.Pointer[Log]

func init() {
	var def Log = &Logger{
		Level:       INF,
		OutputTime:  true,
		OutputDebug: os.Stdout,
		OutputInfo:  os.Stdout,
		OutputWarn:  os.Stdout,
		OutputError: os.Stdout,
		WrapPrefix:  ColoredLogWrapper,
	}
	globalLogger.Store(&def)
}

// Default returns the active global logger (never nil).
func Default() Log {
	return *globalLogger.Load()
}

// Setup configures the global logger and syncs log/slog's default logger to it.
func Setup(l Log) {
	if l == nil {
		return
	}
	globalLogger.Store(&l)
	if sl := l.Slog(); sl != nil {
		slog.SetDefault(sl)
	}
}

// SetupSlog configures the global logger with any slog.Handler.
func SetupSlog(handler slog.Handler, opts ...Option) Log {
	l := New(handler, opts...)
	Setup(l)
	return l
}

// IntoContext stores l on ctx so downstream code calling Ctx(ctx) or FromContext(ctx)
// inherits its namespace, level, and structured fields. When l is a *Logger or *scopedLogger,
// the returned *scopedLogger implements context.Context directly to avoid a second allocation.
func IntoContext(ctx context.Context, l Log) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if l == nil {
		return ctx
	}
	switch v := l.(type) {
	case *Logger:
		return &scopedLogger{Context: ctx, base: v}
	case *scopedLogger:
		return &scopedLogger{
			Context: ctx,
			base:    v.base,
			attrs:   v.attrs,
			groups:  v.groups,
		}
	default:
		return context.WithValue(ctx, loggerContextKey{}, l)
	}
}

func rawFromContext(ctx context.Context) Log {
	if ctx != nil {
		if s, ok := ctx.(*scopedLogger); ok {
			return s
		}
		if l, ok := ctx.Value(loggerContextKey{}).(Log); ok && l != nil {
			return l
		}
	}
	return Default()
}

// FromContext returns the logger stored in ctx (bound to ctx), or Default().WithContext(ctx).
func FromContext(ctx context.Context) Log {
	if ctx == nil {
		return Default()
	}
	if s, ok := ctx.(*scopedLogger); ok {
		return s
	}
	l := rawFromContext(ctx)
	return l.WithContext(ctx)
}

// Ctx is a short alias for FromContext.
func Ctx(ctx context.Context) Log {
	return FromContext(ctx)
}

// Slog returns a *slog.Logger from ctx (if provided) or the active global logger.
func Slog(ctx ...context.Context) *slog.Logger {
	if len(ctx) > 0 && ctx[0] != nil {
		return FromContext(ctx[0]).Slog()
	}
	return Default().Slog()
}

func Writer(level LogLevel) io.Writer {
	return Default().Writer(level)
}

func PWriter(label string, level LogLevel) io.Writer {
	return Default().PWriter(label, level)
}

func NameSpace(label string) Log {
	return Default().NameSpace(label)
}

func With(args ...any) Log {
	return Default().With(args...)
}

func WithGroup(name string) Log {
	return Default().WithGroup(name)
}

func SetOutput(level LogLevel, w io.Writer) {
	Default().SetOutput(level, w)
}

func SetLevel(level LogLevel) {
	Default().SetLevel(level)
}

func SetNamespaceLevel(namespace string, level LogLevel) {
	Default().SetNamespaceLevel(namespace, level)
}

func AddNamespaceHandler(namespace string, h slog.Handler) {
	Default().AddNamespaceHandler(namespace, h)
}

func GetLevel() LogLevel {
	return Default().GetLevel()
}

func Debug(ctx context.Context, args ...interface{}) {
	rawFromContext(ctx).Debug(ctx, args...)
}

func Info(ctx context.Context, args ...interface{}) {
	rawFromContext(ctx).Info(ctx, args...)
}

func Warn(ctx context.Context, args ...interface{}) {
	rawFromContext(ctx).Warn(ctx, args...)
}

func Error(ctx context.Context, args ...interface{}) {
	rawFromContext(ctx).Error(ctx, args...)
}

func Fatal(ctx context.Context, errorcode int, args ...interface{}) {
	rawFromContext(ctx).Fatal(ctx, errorcode, args...)
}

func Debugf(ctx context.Context, format string, args ...interface{}) {
	rawFromContext(ctx).Debugf(ctx, format, args...)
}

func Infof(ctx context.Context, format string, args ...interface{}) {
	rawFromContext(ctx).Infof(ctx, format, args...)
}

func Warnf(ctx context.Context, format string, args ...interface{}) {
	rawFromContext(ctx).Warnf(ctx, format, args...)
}

func Errorf(ctx context.Context, format string, args ...interface{}) {
	rawFromContext(ctx).Errorf(ctx, format, args...)
}

func Fatalf(ctx context.Context, errorcode int, format string, args ...interface{}) {
	rawFromContext(ctx).Fatalf(ctx, errorcode, format, args...)
}

func Logf(ctx context.Context, level LogLevel, format string, args ...interface{}) {
	rawFromContext(ctx).Logf(ctx, level, format, args...)
}
