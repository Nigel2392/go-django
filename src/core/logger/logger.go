package logger

import (
	"bytes"
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type LogLevel int8

func (l LogLevel) String() string {
	if s, ok := levelMap[l]; ok {
		return s
	}
	switch {
	case l <= DBG:
		return levelMap[DBG]
	case l >= CRIT:
		return levelMap[CRIT]
	default:
		return levelMap[INF]
	}
}

func (l LogLevel) LT(other LogLevel) bool {
	return l <= other
}

// Level implements slog.Leveler.
func (l LogLevel) Level() slog.Level {
	return l.SlogLevel()
}

// SlogLevel converts a go-django LogLevel to the corresponding slog.Level.
func (l LogLevel) SlogLevel() slog.Level {
	switch {
	case l <= DBG:
		return slog.LevelDebug
	case l == INF:
		return slog.LevelInfo
	case l == WRN:
		return slog.LevelWarn
	case l == ERR:
		return slog.LevelError
	default:
		return slog.LevelError + 4
	}
}

// FromSlogLevel converts a slog.Level into the nearest go-django LogLevel.
func FromSlogLevel(level slog.Level) LogLevel {
	switch {
	case level < slog.LevelInfo:
		return DBG
	case level < slog.LevelWarn:
		return INF
	case level < slog.LevelError:
		return WRN
	case level < slog.LevelError+4:
		return ERR
	default:
		return CRIT
	}
}

func (l LogLevel) Value() (driver.Value, error) {
	return int64(l), nil
}

func (l *LogLevel) Scan(value interface{}) error {
	var s string
	switch v := value.(type) {
	case string:
		s = v
	case []byte:
		s = string(v)
	case int64, int32, int16, int8, int:
		*l = LogLevel(reflect.ValueOf(v).Int())
		return nil
	case uint64, uint32, uint16, uint8, uint:
		*l = LogLevel(reflect.ValueOf(v).Uint())
		return nil
	default:
		return fmt.Errorf("cannot scan %T into LogLevel", value)
	}
	var level, ok = revMap[s]
	if !ok {
		return fmt.Errorf("unknown log level %q", s)
	}
	*l = level
	return nil
}

var (
	ErrOutputInvalid = errors.New("output is invalid")

	levelMap = map[LogLevel]string{
		DBG:  "DEBUG",
		INF:  "INFO",
		WRN:  "WARN",
		ERR:  "ERROR",
		CRIT: "CRITICAL",
	}

	revMap = map[string]LogLevel{
		levelMap[DBG]:  DBG,
		levelMap[INF]:  INF,
		levelMap[WRN]:  WRN,
		levelMap[ERR]:  ERR,
		levelMap[CRIT]: CRIT,
	}
)

const (
	// DBG is the lowest log level.
	DBG LogLevel = iota

	// INF is the default log level.
	INF

	// WRN is used for warnings.
	WRN

	// ERR is used for errors.
	ERR

	// CRIT is used for critical errors that should not be ignored.
	CRIT LogLevel = 100

	// OutputAll is used to output all log levels in the SetOutput function.
	OutputAll LogLevel = -1
)

func ParseLogLevel(s string) (LogLevel, error) {
	s = strings.ToUpper(s)
	var l, ok = revMap[s]
	if !ok {
		return INF, fmt.Errorf("unknown log level %q", s)
	}
	return l, nil
}

type LogWriter struct {
	Logger *Logger
	Level  LogLevel
}

func (lw *LogWriter) Write(p []byte) (n int, err error) {
	if lw.Logger == nil {
		return 0, ErrOutputInvalid
	}
	c := lw.Logger.effectiveContext()
	if !lw.Logger.enabled(c, lw.Level) {
		return len(p), nil
	}
	out := lw.Logger.Output(lw.Level)
	if out == nil || out == io.Discard {
		return len(p), nil
	}
	root := lw.Logger.ensureRoot()
	root.writeMu.Lock()
	defer root.writeMu.Unlock()

	var b bytes.Buffer
	lw.Logger.writePrefix(lw.Level, &b)
	b.Write(p)
	lw.Logger.writeSuffix(&b)
	return out.Write(b.Bytes())
}

type Log interface {
	// Getters

	// Writer returns a new io.Writer that writes to the log output for the given log level.
	Writer(level LogLevel) io.Writer

	// PWriter returns a new io.Writer that writes to the log output for the given log level with a prefix.
	PWriter(label string, level LogLevel) io.Writer

	// NameSpace returns a Log for the given child namespace node in the logger tree.
	NameSpace(label string) Log

	// With returns a derived Log carrying structured slog key-value pairs or slog.Attr values.
	With(args ...any) Log

	// WithGroup returns a derived Log grouping subsequent structured attributes under name.
	WithGroup(name string) Log

	// WithContext returns a derived Log bound to ctx for context extractors and slog handlers.
	WithContext(ctx context.Context) Log

	// Slog returns a *slog.Logger backed by this logger's handler, namespace, and attributes.
	Slog() *slog.Logger

	// GetLevel retrieves the loglevel for the current logger.
	GetLevel() LogLevel

	// Setters

	// SetOutput sets the output for the given log level.
	SetOutput(level LogLevel, w io.Writer)

	// SetLevel sets the current log level.
	//
	// Log messages with a log level lower than the current log level will not be written.
	SetLevel(level LogLevel)

	// SetNamespaceLevel sets a dynamic level override for a specific namespace (e.g. "SQL", "shop / payments").
	SetNamespaceLevel(namespace string, level LogLevel)

	// AddNamespaceHandler registers an additional slog.Handler that receives log records
	// for the given namespace and any of its sub-namespaces alongside the root handler.
	AddNamespaceHandler(namespace string, h slog.Handler)

	// Logging

	// Log a debug message.
	Debug(ctx context.Context, args ...interface{})

	// Log an info message.
	Info(ctx context.Context, args ...interface{})

	// Log a warning message.
	Warn(ctx context.Context, args ...interface{})

	// Log an error message.
	Error(ctx context.Context, args ...interface{})

	// Log a message and exit the program with the given error code.
	Fatal(ctx context.Context, errorcode int, args ...interface{})

	// Log a format- and args-based debug message.
	Debugf(ctx context.Context, format string, args ...interface{})

	// Log a format- and args-based info message.
	Infof(ctx context.Context, format string, args ...interface{})

	// Log a format- and args-based warning message.
	Warnf(ctx context.Context, format string, args ...interface{})

	// Log a format- and args-based error message.
	Errorf(ctx context.Context, format string, args ...interface{})

	// Log a format- and args-based message and exit the program with the given error code.
	Fatalf(ctx context.Context, errorcode int, format string, args ...interface{})

	// Log a message at the given log level.
	Log(ctx context.Context, level LogLevel, args ...interface{})

	// Log a format string at the given log level.
	Logf(ctx context.Context, level LogLevel, format string, args ...interface{})

	// WriteString writes a string to the log output.
	WriteString(s string) (n int, err error)
}

// Option configures a Logger created via New.
type Option func(*Logger)

// WithLevel sets the minimum log level.
func WithLevel(level LogLevel) Option {
	return func(l *Logger) {
		l.SetLevel(level)
	}
}

// WithPrefix sets the root namespace/prefix.
func WithPrefix(prefix string) Option {
	return func(l *Logger) {
		l.setPrefix(prefix)
	}
}

// WithNamespaceLevel configures a per-namespace level override.
func WithNamespaceLevel(namespace string, level LogLevel) Option {
	return func(l *Logger) {
		l.SetNamespaceLevel(namespace, level)
	}
}

// WithNamespaceHandler registers an additional slog.Handler for a specific namespace
// and its sub-namespaces.
func WithNamespaceHandler(namespace string, h slog.Handler) Option {
	return func(l *Logger) {
		l.AddNamespaceHandler(namespace, h)
	}
}

type consoleOutputs struct {
	debug, info, warn, err io.Writer
}

// Logger is a node in a statically built namespace tree supporting dynamic per-node levels,
// per-namespace slog.Handler fan-out, context extractors, secret redaction, and pluggable
// slog.Handler backends.
type Logger struct {
	// Level is the initial log level (mutations via SetLevel update the node atomically).
	Level LogLevel

	// Prefix is the display prefix for this node (e.g. "django / shop / payments").
	Prefix string

	// Suffix is an optional suffix appended to console log messages.
	Suffix string

	// OutputTime displays a timestamp alongside console log messages.
	OutputTime bool

	// Outputs for the default console writer (on root).
	OutputDebug io.Writer
	OutputInfo  io.Writer
	OutputWarn  io.Writer
	OutputError io.Writer

	// WrapPrefix optionally transforms/colorizes the console prefix.
	WrapPrefix func(context.Context, LogLevel, string) string

	// Context binds a default context for context extractors and slog handlers.
	Context context.Context

	// Handler overrides the default console writer with any slog.Handler
	// (e.g., slog.NewJSONHandler, slog.NewMultiHandler, OTel).
	Handler slog.Handler

	// Tree structure: built lazily as namespaces are accessed and reused across calls.
	segment       string
	parent        *Logger
	root          atomic.Pointer[Logger]
	mu            sync.RWMutex
	children      map[string]*Logger
	level         atomic.Int32 // -1 = inherit from parent
	extraHandlers atomic.Pointer[[]slog.Handler]

	// Root-only fields (accessed via ensureRoot()).
	writeMu        sync.Mutex
	outputs        atomic.Pointer[consoleOutputs]
	wrappedHandler slog.Handler
}

// New constructs a root Logger backed by any slog.Handler (wrapped with context extraction
// and safety.IsSecretField redaction). If handler is nil, the default console writer is used.
func New(handler slog.Handler, opts ...Option) *Logger {
	l := &Logger{
		Level:       INF,
		OutputTime:  true,
		OutputDebug: os.Stdout,
		OutputInfo:  os.Stdout,
		OutputWarn:  os.Stdout,
		OutputError: os.Stdout,
		WrapPrefix:  ColoredLogWrapper,
		Handler:     handler,
	}
	l.ensureRoot()
	for _, opt := range opts {
		if opt != nil {
			opt(l)
		}
	}
	return l
}

func (l *Logger) ensureRoot() *Logger {
	if r := l.root.Load(); r != nil {
		return r
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if r := l.root.Load(); r != nil {
		return r
	}
	l.level.Store(int32(l.Level))
	outDebug, outInfo, outWarn, outError := resolveOutputs(
		l.OutputDebug, l.OutputInfo, l.OutputWarn, l.OutputError,
	)
	l.outputs.Store(&consoleOutputs{
		debug: outDebug,
		info:  outInfo,
		warn:  outWarn,
		err:   outError,
	})
	l.wrappedHandler = l.Handler
	l.root.Store(l)
	return l
}

func (l *Logger) setPrefix(prefix string) {
	l.ensureRoot()
	l.mu.Lock()
	l.Prefix = prefix
	children := l.children
	l.mu.Unlock()
	for _, c := range children {
		c.refreshPrefix(prefix)
	}
}

func (l *Logger) refreshPrefix(parentPrefix string) {
	l.mu.Lock()
	if parentPrefix != "" {
		l.Prefix = parentPrefix + " / " + l.segment
	} else {
		l.Prefix = l.segment
	}
	prefix := l.Prefix
	children := l.children
	l.mu.Unlock()
	for _, c := range children {
		c.refreshPrefix(prefix)
	}
}

func (l *Logger) getOrCreateChild(root *Logger, seg string) *Logger {
	l.mu.RLock()
	if c, ok := l.children[seg]; ok {
		l.mu.RUnlock()
		return c
	}
	l.mu.RUnlock()

	l.mu.Lock()
	defer l.mu.Unlock()
	if c, ok := l.children[seg]; ok {
		return c
	}
	if l.children == nil {
		l.children = make(map[string]*Logger, 4)
	}
	prefix := seg
	if l.Prefix != "" {
		prefix = l.Prefix + " / " + seg
	}
	c := &Logger{
		Prefix:  prefix,
		segment: seg,
		parent:  l,
	}
	c.level.Store(-1)
	c.root.Store(root)
	l.children[seg] = c
	return c
}

func (l *Logger) child(label string) *Logger {
	if label == "" {
		return l
	}
	root := l.ensureRoot()
	if !strings.Contains(label, " / ") {
		if l == root && root.Prefix != "" && label == root.Prefix {
			return l
		}
		return l.getOrCreateChild(root, label)
	}
	cur := l
	first := true
	for seg := range strings.SplitSeq(label, " / ") {
		if seg == "" {
			continue
		}
		if first && cur == root && root.Prefix != "" && seg == root.Prefix {
			first = false
			continue
		}
		first = false
		cur = cur.getOrCreateChild(root, seg)
	}
	return cur
}

// SetOutput sets the output for the given log level across this logger tree.
func (l *Logger) SetOutput(level LogLevel, w io.Writer) {
	root := l.ensureRoot()
	root.mu.Lock()
	switch level {
	case DBG:
		root.OutputDebug = w
	case INF:
		root.OutputInfo = w
	case WRN:
		root.OutputWarn = w
	case ERR:
		root.OutputError = w
	case OutputAll:
		root.OutputDebug = w
		root.OutputInfo = w
		root.OutputWarn = w
		root.OutputError = w
	}
	outDebug, outInfo, outWarn, outError := resolveOutputs(
		root.OutputDebug, root.OutputInfo, root.OutputWarn, root.OutputError,
	)
	root.outputs.Store(&consoleOutputs{
		debug: outDebug,
		info:  outInfo,
		warn:  outWarn,
		err:   outError,
	})
	root.mu.Unlock()
}

// Output returns the configured io.Writer for the given log level.
func (l *Logger) Output(level LogLevel) io.Writer {
	outs := l.ensureRoot().outputs.Load()
	switch {
	case level <= DBG:
		return outs.debug
	case level == INF:
		return outs.info
	case level == WRN:
		return outs.warn
	default:
		return outs.err
	}
}

// SetLevel dynamically updates the minimum log level for this node and any descendants
// that inherit from it.
func (l *Logger) SetLevel(level LogLevel) {
	l.ensureRoot()
	l.level.Store(int32(level))
	l.Level = level
}

// GetLevel retrieves the effective minimum log level for this node by walking up the tree.
func (l *Logger) GetLevel() LogLevel {
	l.ensureRoot()
	for n := l; n != nil; n = n.parent {
		if lvl := n.level.Load(); lvl >= 0 {
			return LogLevel(lvl)
		}
	}
	return INF
}

// SetNamespaceLevel sets a dynamic minimum log level override for a specific namespace path
// (e.g. "SQL", "shop", "shop / payments").
func (l *Logger) SetNamespaceLevel(namespace string, level LogLevel) {
	if namespace == "" {
		l.SetLevel(level)
		return
	}
	l.child(namespace).SetLevel(level)
}

// AddNamespaceHandler registers an additional slog.Handler (wrapped with context extraction
// and safety.IsSecretField redaction) on the given namespace node. Records logged to that
// namespace or any of its descendants are fanned out to it alongside the root handler.
// An empty namespace attaches the handler to this node (all descendants when called on root).
func (l *Logger) AddNamespaceHandler(namespace string, h slog.Handler) {
	if h == nil {
		return
	}
	l.ensureRoot()
	target := l
	if namespace != "" {
		target = l.child(namespace)
	}
	target.addHandler(h)
}

func (l *Logger) addHandler(h slog.Handler) {
	l.mu.Lock()
	var next []slog.Handler
	if cur := l.extraHandlers.Load(); cur != nil {
		next = make([]slog.Handler, len(*cur)+1)
		copy(next, *cur)
		next[len(*cur)] = h
	} else {
		next = []slog.Handler{h}
	}
	l.extraHandlers.Store(&next)
	l.mu.Unlock()
}

// NameSpace returns the cached child *Logger node for label (building tree nodes lazily).
func (l *Logger) NameSpace(label string) Log {
	return l.child(label)
}

// With returns a lightweight scoped Log carrying structured slog key-value pairs or slog.Attr values.
func (l *Logger) With(args ...any) Log {
	if len(args) == 0 {
		return l
	}
	attrs := argsToAttrs(args)
	redactAttrsInPlace(l.effectiveContext(), attrs)
	return &scopedLogger{
		Context: l.Context,
		base:    l,
		attrs:   attrs,
	}
}

// WithGroup returns a lightweight scoped Log that groups subsequent structured attributes under name.
func (l *Logger) WithGroup(name string) Log {
	if name == "" {
		return l
	}
	return &scopedLogger{
		Context: l.Context,
		base:    l,
		groups:  []string{name},
	}
}

// WithContext returns a lightweight scoped Log bound to ctx (and implementing context.Context).
func (l *Logger) WithContext(ctx context.Context) Log {
	if ctx == nil {
		return l
	}
	if l.Context == ctx {
		return l
	}
	return &scopedLogger{
		Context: ctx,
		base:    l,
	}
}

// Slog returns a *slog.Logger backed by this logger node.
func (l *Logger) Slog() *slog.Logger {
	return slog.New(&loggerBridgeHandler{base: l, ctx: l.Context})
}

// Writer returns a new io.Writer that writes to the log output for the given log level.
func (l *Logger) Writer(level LogLevel) io.Writer {
	return &LogWriter{
		Logger: l,
		Level:  level,
	}
}

// PWriter returns a new io.Writer that writes to the log output for the given log level with a prefix.
func (l *Logger) PWriter(label string, level LogLevel) io.Writer {
	return &LogWriter{
		Logger: l.child(label),
		Level:  level,
	}
}

func (l *Logger) effectiveContext(ctx ...context.Context) context.Context {
	if len(ctx) > 0 && ctx[0] != nil {
		return ctx[0]
	}
	if l.Context != nil {
		return l.Context
	}
	return context.Background()
}

func (l *Logger) enabled(ctx context.Context, level LogLevel) bool {
	if level < l.GetLevel() {
		return false
	}
	root := l.ensureRoot()
	if root.wrappedHandler == nil {
		return true
	}
	slogLevel := level.SlogLevel()
	if root.wrappedHandler.Enabled(ctx, slogLevel) {
		return true
	}
	for n := l; n != nil; n = n.parent {
		if hs := n.extraHandlers.Load(); hs != nil {
			for _, eh := range *hs {
				if eh.Enabled(ctx, slogLevel) {
					return true
				}
			}
		}
	}
	return false
}

func sprintArgs(args []interface{}) string {
	if len(args) == 1 {
		if s, ok := args[0].(string); ok {
			return s
		}
	}
	return fmt.Sprint(args...)
}

func (l *Logger) Debug(ctx context.Context, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if l.enabled(c, DBG) {
		l.emit(c, DBG, sprintArgs(args), nil, nil)
	}
}

func (l *Logger) Info(ctx context.Context, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if l.enabled(c, INF) {
		l.emit(c, INF, sprintArgs(args), nil, nil)
	}
}

func (l *Logger) Warn(ctx context.Context, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if l.enabled(c, WRN) {
		l.emit(c, WRN, sprintArgs(args), nil, nil)
	}
}

func (l *Logger) Error(ctx context.Context, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if l.enabled(c, ERR) {
		l.emit(c, ERR, sprintArgs(args), nil, nil)
	}
}

func (l *Logger) Fatal(ctx context.Context, errorcode int, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if l.enabled(c, CRIT) {
		l.emit(c, CRIT, sprintArgs(args), nil, nil)
	}
	os.Exit(errorcode)
}

func (l *Logger) Debugf(ctx context.Context, format string, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if l.enabled(c, DBG) {
		l.emit(c, DBG, fmt.Sprintf(format, args...), nil, nil)
	}
}

func (l *Logger) Infof(ctx context.Context, format string, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if l.enabled(c, INF) {
		l.emit(c, INF, fmt.Sprintf(format, args...), nil, nil)
	}
}

func (l *Logger) Warnf(ctx context.Context, format string, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if l.enabled(c, WRN) {
		l.emit(c, WRN, fmt.Sprintf(format, args...), nil, nil)
	}
}

func (l *Logger) Errorf(ctx context.Context, format string, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if l.enabled(c, ERR) {
		l.emit(c, ERR, fmt.Sprintf(format, args...), nil, nil)
	}
}

func (l *Logger) Fatalf(ctx context.Context, errorcode int, format string, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if l.enabled(c, CRIT) {
		l.emit(c, CRIT, fmt.Sprintf(format, args...), nil, nil)
	}
	os.Exit(errorcode)
}

func (l *Logger) Log(ctx context.Context, level LogLevel, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if l.enabled(c, level) {
		l.emit(c, level, sprintArgs(args), nil, nil)
	}
}

func (l *Logger) Logf(ctx context.Context, level LogLevel, format string, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if l.enabled(c, level) {
		l.emit(c, level, fmt.Sprintf(format, args...), nil, nil)
	}
}

func (l *Logger) WriteString(s string) (int, error) {
	c := l.effectiveContext()
	level := l.GetLevel()
	if level < DBG || level > CRIT {
		level = INF
	}
	if l.enabled(c, level) {
		l.emit(c, level, s, nil, nil)
	}
	return len(s), nil
}

func (l *Logger) writePrefix(level LogLevel, w io.Writer) {
	root := l.ensureRoot()
	var b bytes.Buffer
	b.WriteByte('[')
	b.WriteString(level.String())
	if l.Prefix != "" {
		b.WriteString(" / ")
		b.WriteString(l.Prefix)
	}
	if root.OutputTime {
		b.WriteString(" / ")
		b.WriteString(time.Now().Format("2006-01-02 15:04:05"))
	}
	b.WriteString("]: ")

	prefix := b.String()
	if root.WrapPrefix != nil {
		prefix = root.WrapPrefix(l.effectiveContext(), level, prefix)
	}
	_, _ = w.Write([]byte(prefix))
}

func (l *Logger) writeSuffix(w io.Writer) {
	root := l.ensureRoot()
	if root.Suffix != "" {
		_, _ = w.Write([]byte(" "))
		_, _ = w.Write([]byte(root.Suffix))
	}
}

func (l *Logger) emit(ctx context.Context, level LogLevel, msg string, attrs []slog.Attr, groups []string) {
	rec := slog.NewRecord(time.Now(), level.SlogLevel(), msg, 0)
	_ = l.handleRecord(ctx, rec, attrs, groups)
}

func (l *Logger) writeConsole(ctx context.Context, root *Logger, r slog.Record, attrs []slog.Attr, groups []string) error {
	lvl := FromSlogLevel(r.Level)
	out := l.Output(lvl)
	if out == nil || out == io.Discard {
		return nil
	}

	b := consoleBufPool.Get().(*bytes.Buffer)
	b.Reset()
	defer func() {
		if b.Cap() <= 64*1024 {
			consoleBufPool.Put(b)
		}
	}()

	formatConsolePrefix(b, ctx, lvl, l.Prefix, root.OutputTime, "2006-01-02 15:04:05", root.WrapPrefix, r.Time)
	b.WriteString(r.Message)

	for _, a := range ContextAttrs(ctx) {
		appendAttr(b, "", a)
	}
	for _, a := range attrs {
		appendAttr(b, "", a)
	}

	var recPrefix string
	for _, g := range groups {
		if g != "" {
			recPrefix += g + "."
		}
	}
	if r.NumAttrs() > 0 {
		r.Attrs(func(a slog.Attr) bool {
			appendAttr(b, recPrefix, redactAttr(ctx, a))
			return true
		})
	}
	if ctx != nil {
		for _, fn := range loadContextExtractors() {
			if extracted := fn(ctx); len(extracted) > 0 {
				for _, a := range extracted {
					appendAttr(b, recPrefix, redactAttr(ctx, a))
				}
			}
		}
	}

	if root.Suffix != "" {
		b.WriteByte(' ')
		b.WriteString(root.Suffix)
	}
	b.WriteByte('\n')

	root.writeMu.Lock()
	_, err := out.Write(b.Bytes())
	root.writeMu.Unlock()
	return err
}

func (l *Logger) prepareSlogRecord(ctx context.Context, r slog.Record, attrs []slog.Attr, groups []string) slog.Record {
	ext := loadContextExtractors()
	ctxAttrs := ContextAttrs(ctx)
	needsClean := r.NumAttrs() > 0 || (ctx != nil && len(ext) > 0)
	needsInlineMeta := len(groups) == 0 && (l.Prefix != "" || len(attrs) > 0 || len(ctxAttrs) > 0)
	if !needsClean && !needsInlineMeta {
		return r
	}

	rec := slog.NewRecord(r.Time, r.Level, r.Message, r.PC)
	if len(groups) == 0 {
		if l.Prefix != "" {
			rec.AddAttrs(slog.String("namespace", l.Prefix))
		}
		if len(ctxAttrs) > 0 {
			rec.AddAttrs(ctxAttrs...)
		}
		if len(attrs) > 0 {
			rec.AddAttrs(attrs...)
		}
	}
	if r.NumAttrs() > 0 {
		r.Attrs(func(a slog.Attr) bool {
			rec.AddAttrs(redactAttr(ctx, a))
			return true
		})
	}
	if ctx != nil {
		for _, fn := range ext {
			if extracted := fn(ctx); len(extracted) > 0 {
				for _, a := range extracted {
					rec.AddAttrs(redactAttr(ctx, a))
				}
			}
		}
	}
	return rec
}

func (l *Logger) dispatchHandler(ctx context.Context, h slog.Handler, rec slog.Record, attrs []slog.Attr, groups []string) error {
	if !h.Enabled(ctx, rec.Level) {
		return nil
	}
	if len(groups) == 0 {
		return h.Handle(ctx, rec)
	}
	if l.Prefix != "" {
		h = h.WithAttrs([]slog.Attr{slog.String("namespace", l.Prefix)})
	}
	if ctxAttrs := ContextAttrs(ctx); len(ctxAttrs) > 0 {
		h = h.WithAttrs(ctxAttrs)
	}
	if len(attrs) > 0 {
		h = h.WithAttrs(attrs)
	}
	for _, g := range groups {
		h = h.WithGroup(g)
	}
	return h.Handle(ctx, rec)
}

func (l *Logger) handleRecord(ctx context.Context, r slog.Record, attrs []slog.Attr, groups []string) error {
	if ctx == nil {
		ctx = l.effectiveContext()
	}
	root := l.ensureRoot()

	var firstErr error
	var extraErrs []error
	recordErr := func(err error) {
		if err == nil {
			return
		}
		if firstErr == nil {
			firstErr = err
		} else {
			extraErrs = append(extraErrs, err)
		}
	}

	var (
		prepared    bool
		preparedRec slog.Record
	)
	getPrepared := func() slog.Record {
		if !prepared {
			preparedRec = l.prepareSlogRecord(ctx, r, attrs, groups)
			prepared = true
		}
		return preparedRec
	}

	if root.wrappedHandler != nil {
		if root.wrappedHandler.Enabled(ctx, r.Level) {
			recordErr(l.dispatchHandler(ctx, root.wrappedHandler, getPrepared(), attrs, groups))
		}
	} else {
		recordErr(l.writeConsole(ctx, root, r, attrs, groups))
	}

	for n := l; n != nil; n = n.parent {
		if hs := n.extraHandlers.Load(); hs != nil {
			for _, eh := range *hs {
				if !eh.Enabled(ctx, r.Level) {
					continue
				}
				recordErr(l.dispatchHandler(ctx, eh, getPrepared().Clone(), attrs, groups))
			}
		}
	}

	if len(extraErrs) == 0 {
		return firstErr
	}
	return errors.Join(append([]error{firstErr}, extraErrs...)...)
}

// scopedLogger is a lightweight ephemeral Log wrapper for With/WithGroup/WithContext
// that also embeds context.Context so IntoContext/FromContext avoid double allocations.
type scopedLogger struct {
	context.Context
	base   *Logger
	attrs  []slog.Attr
	groups []string
}

func (s *scopedLogger) Deadline() (time.Time, bool) {
	if s.Context == nil {
		return time.Time{}, false
	}
	return s.Context.Deadline()
}

func (s *scopedLogger) Done() <-chan struct{} {
	if s.Context == nil {
		return nil
	}
	return s.Context.Done()
}

func (s *scopedLogger) Err() error {
	if s.Context == nil {
		return nil
	}
	return s.Context.Err()
}

func (s *scopedLogger) Value(key any) any {
	if key == (loggerContextKey{}) {
		return s
	}
	if s.Context == nil {
		return nil
	}
	return s.Context.Value(key)
}

func (s *scopedLogger) effectiveContext(ctx ...context.Context) context.Context {
	if len(ctx) > 0 && ctx[0] != nil {
		return ctx[0]
	}
	if s.Context != nil {
		return s.Context
	}
	return s.base.effectiveContext()
}

func (s *scopedLogger) Writer(level LogLevel) io.Writer {
	return s.base.Writer(level)
}

func (s *scopedLogger) PWriter(label string, level LogLevel) io.Writer {
	return s.base.PWriter(label, level)
}

func (s *scopedLogger) NameSpace(label string) Log {
	child := s.base.child(label)
	if child == s.base {
		return s
	}
	return &scopedLogger{
		Context: s.Context,
		base:    child,
		attrs:   s.attrs,
		groups:  s.groups,
	}
}

func (s *scopedLogger) With(args ...any) Log {
	if len(args) == 0 {
		return s
	}
	added := argsToAttrs(args)
	redactAttrsInPlace(s.effectiveContext(), added)
	for i := len(s.groups) - 1; i >= 0; i-- {
		added = []slog.Attr{{Key: s.groups[i], Value: slog.GroupValue(added...)}}
	}
	merged := make([]slog.Attr, len(s.attrs)+len(added))
	copy(merged, s.attrs)
	copy(merged[len(s.attrs):], added)
	return &scopedLogger{
		Context: s.Context,
		base:    s.base,
		attrs:   merged,
		groups:  s.groups,
	}
}

func (s *scopedLogger) WithGroup(name string) Log {
	if name == "" {
		return s
	}
	groups := make([]string, len(s.groups)+1)
	copy(groups, s.groups)
	groups[len(s.groups)] = name
	return &scopedLogger{
		Context: s.Context,
		base:    s.base,
		attrs:   s.attrs,
		groups:  groups,
	}
}

func (s *scopedLogger) WithContext(ctx context.Context) Log {
	if ctx == nil || ctx == s.Context || ctx == s {
		return s
	}
	return &scopedLogger{
		Context: ctx,
		base:    s.base,
		attrs:   s.attrs,
		groups:  s.groups,
	}
}

func (s *scopedLogger) Slog() *slog.Logger {
	return slog.New(&loggerBridgeHandler{
		base:   s.base,
		ctx:    s.Context,
		attrs:  s.attrs,
		groups: s.groups,
	})
}

func (s *scopedLogger) GetLevel() LogLevel                                  { return s.base.GetLevel() }
func (s *scopedLogger) SetOutput(level LogLevel, w io.Writer)               { s.base.SetOutput(level, w) }
func (s *scopedLogger) SetLevel(level LogLevel)                             { s.base.SetLevel(level) }
func (s *scopedLogger) SetNamespaceLevel(namespace string, level LogLevel)  { s.base.SetNamespaceLevel(namespace, level) }
func (s *scopedLogger) AddNamespaceHandler(namespace string, h slog.Handler) { s.base.AddNamespaceHandler(namespace, h) }

func (s *scopedLogger) Debug(ctx context.Context, args ...interface{}) {
	c := s.effectiveContext(ctx)
	if s.base.enabled(c, DBG) {
		s.base.emit(c, DBG, sprintArgs(args), s.attrs, s.groups)
	}
}

func (s *scopedLogger) Info(ctx context.Context, args ...interface{}) {
	c := s.effectiveContext(ctx)
	if s.base.enabled(c, INF) {
		s.base.emit(c, INF, sprintArgs(args), s.attrs, s.groups)
	}
}

func (s *scopedLogger) Warn(ctx context.Context, args ...interface{}) {
	c := s.effectiveContext(ctx)
	if s.base.enabled(c, WRN) {
		s.base.emit(c, WRN, sprintArgs(args), s.attrs, s.groups)
	}
}

func (s *scopedLogger) Error(ctx context.Context, args ...interface{}) {
	c := s.effectiveContext(ctx)
	if s.base.enabled(c, ERR) {
		s.base.emit(c, ERR, sprintArgs(args), s.attrs, s.groups)
	}
}

func (s *scopedLogger) Fatal(ctx context.Context, errorcode int, args ...interface{}) {
	c := s.effectiveContext(ctx)
	if s.base.enabled(c, CRIT) {
		s.base.emit(c, CRIT, sprintArgs(args), s.attrs, s.groups)
	}
	os.Exit(errorcode)
}

func (s *scopedLogger) Debugf(ctx context.Context, format string, args ...interface{}) {
	c := s.effectiveContext(ctx)
	if s.base.enabled(c, DBG) {
		s.base.emit(c, DBG, fmt.Sprintf(format, args...), s.attrs, s.groups)
	}
}

func (s *scopedLogger) Infof(ctx context.Context, format string, args ...interface{}) {
	c := s.effectiveContext(ctx)
	if s.base.enabled(c, INF) {
		s.base.emit(c, INF, fmt.Sprintf(format, args...), s.attrs, s.groups)
	}
}

func (s *scopedLogger) Warnf(ctx context.Context, format string, args ...interface{}) {
	c := s.effectiveContext(ctx)
	if s.base.enabled(c, WRN) {
		s.base.emit(c, WRN, fmt.Sprintf(format, args...), s.attrs, s.groups)
	}
}

func (s *scopedLogger) Errorf(ctx context.Context, format string, args ...interface{}) {
	c := s.effectiveContext(ctx)
	if s.base.enabled(c, ERR) {
		s.base.emit(c, ERR, fmt.Sprintf(format, args...), s.attrs, s.groups)
	}
}

func (s *scopedLogger) Fatalf(ctx context.Context, errorcode int, format string, args ...interface{}) {
	c := s.effectiveContext(ctx)
	if s.base.enabled(c, CRIT) {
		s.base.emit(c, CRIT, fmt.Sprintf(format, args...), s.attrs, s.groups)
	}
	os.Exit(errorcode)
}

func (s *scopedLogger) Log(ctx context.Context, level LogLevel, args ...interface{}) {
	c := s.effectiveContext(ctx)
	if s.base.enabled(c, level) {
		s.base.emit(c, level, sprintArgs(args), s.attrs, s.groups)
	}
}

func (s *scopedLogger) Logf(ctx context.Context, level LogLevel, format string, args ...interface{}) {
	c := s.effectiveContext(ctx)
	if s.base.enabled(c, level) {
		s.base.emit(c, level, fmt.Sprintf(format, args...), s.attrs, s.groups)
	}
}

func (s *scopedLogger) WriteString(str string) (int, error) {
	c := s.effectiveContext()
	level := s.base.GetLevel()
	if level < DBG || level > CRIT {
		level = INF
	}
	if s.base.enabled(c, level) {
		s.base.emit(c, level, str, s.attrs, s.groups)
	}
	return len(str), nil
}

// loggerBridgeHandler exposes a *Logger (and optional scoped attrs/groups) as a slog.Handler.
type loggerBridgeHandler struct {
	base   *Logger
	ctx    context.Context
	attrs  []slog.Attr
	groups []string
}

func (b *loggerBridgeHandler) Enabled(ctx context.Context, level slog.Level) bool {
	if ctx == nil {
		ctx = b.ctx
	}
	return b.base.enabled(b.base.effectiveContext(ctx), FromSlogLevel(level))
}

func (b *loggerBridgeHandler) Handle(ctx context.Context, r slog.Record) error {
	if ctx == nil {
		ctx = b.ctx
	}
	return b.base.handleRecord(b.base.effectiveContext(ctx), r, b.attrs, b.groups)
}

func (b *loggerBridgeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return b
	}
	added := slices.Clone(attrs)
	redactAttrsInPlace(b.base.effectiveContext(b.ctx), added)
	for i := len(b.groups) - 1; i >= 0; i-- {
		added = []slog.Attr{{Key: b.groups[i], Value: slog.GroupValue(added...)}}
	}
	merged := make([]slog.Attr, len(b.attrs)+len(added))
	copy(merged, b.attrs)
	copy(merged[len(b.attrs):], added)
	return &loggerBridgeHandler{
		base:   b.base,
		ctx:    b.ctx,
		attrs:  merged,
		groups: b.groups,
	}
}

func redactAttrsInPlace(ctx context.Context, attrs []slog.Attr) {
	for i := range attrs {
		attrs[i] = redactAttr(ctx, attrs[i])
	}
}

func (b *loggerBridgeHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return b
	}
	groups := make([]string, len(b.groups)+1)
	copy(groups, b.groups)
	groups[len(b.groups)] = name
	return &loggerBridgeHandler{
		base:   b.base,
		ctx:    b.ctx,
		attrs:  b.attrs,
		groups: groups,
	}
}

func argsToAttrs(args []any) []slog.Attr {
	attrs := make([]slog.Attr, 0, (len(args)+1)/2)
	for i := 0; i < len(args); {
		switch x := args[i].(type) {
		case slog.Attr:
			attrs = append(attrs, x)
			i++
		case string:
			if i+1 < len(args) {
				attrs = append(attrs, slog.Any(x, args[i+1]))
				i += 2
			} else {
				attrs = append(attrs, slog.String("!BADKEY", x))
				i++
			}
		default:
			attrs = append(attrs, slog.Any("!BADKEY", x))
			i++
		}
	}
	return attrs
}
