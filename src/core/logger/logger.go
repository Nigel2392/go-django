package logger

import (
	"bytes"
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"reflect"
	"runtime"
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
	if !lw.Logger.enabled(lw.Logger.effectiveContext(), lw.Level) {
		return len(p), nil
	}
	out := lw.Logger.Output(lw.Level)
	if out == nil || out == io.Discard {
		return len(p), nil
	}
	st := lw.Logger.ensureState()
	st.writeMu.Lock()
	defer st.writeMu.Unlock()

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

	// NameSpace returns a new Log with the given label as the prefix.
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

	// SetNamespaceLevel sets a dynamic level override for a specific namespace (e.g. "SQL", "trans").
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
		l.Prefix = prefix
		l.resolved.Store(nil)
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

type stateSnapshot struct {
	gen               uint64
	level             LogLevel
	namespaceLevels   map[string]LogLevel
	namespaceHandlers map[string][]slog.Handler
	outDebug          io.Writer
	outInfo           io.Writer
	outWarn           io.Writer
	outError          io.Writer
	handler           slog.Handler
}

type loggerState struct {
	mu       sync.Mutex
	writeMu  sync.Mutex
	levelVar slog.LevelVar
	snap     atomic.Pointer[stateSnapshot]
}

type resolvedLogger struct {
	gen            uint64
	effectiveLevel LogLevel
	rootHandler    slog.Handler
	extraHandlers  []slog.Handler
	rootIsConsole  bool
	isConsoleOnly  bool
}

// Logger is a slog-backed structured & formatted logger supporting live dynamic levels,
// per-namespace overrides, context extractors, secret redaction, and pluggable slog.Handlers.
type Logger struct {
	// Level is the initial log level (mutations via SetLevel update shared state dynamically).
	Level LogLevel

	// Prefix is the namespace/prefix for each log message.
	Prefix string

	// Suffix is an optional suffix appended to console log messages.
	Suffix string

	// OutputTime displays a timestamp alongside console log messages.
	OutputTime bool

	// Outputs for the default console handler.
	OutputDebug io.Writer
	OutputInfo  io.Writer
	OutputWarn  io.Writer
	OutputError io.Writer

	// WrapPrefix optionally transforms/colorizes the console prefix.
	WrapPrefix func(context.Context, LogLevel, string) string

	// Context binds a request/operation context for context extractors and slog handlers.
	Context context.Context

	// Handler overrides the default ConsoleHandler with any slog.Handler
	// (e.g., slog.NewJSONHandler, slog.NewMultiHandler, OTel).
	Handler slog.Handler

	stateMu    sync.Mutex
	state      atomic.Pointer[loggerState]
	resolved   atomic.Pointer[resolvedLogger]
	namespaces []string
	groups     []string
	attrs      []slog.Attr
}

// New constructs a Logger backed by any slog.Handler (wrapped with context extraction
// and safety.IsSecretField redaction). If handler is nil, a default ConsoleHandler is used.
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
	l.ensureState()
	for _, opt := range opts {
		if opt != nil {
			opt(l)
		}
	}
	return l
}

func (l *Logger) ensureState() *loggerState {
	if st := l.state.Load(); st != nil {
		return st
	}
	l.stateMu.Lock()
	defer l.stateMu.Unlock()
	if st := l.state.Load(); st != nil {
		return st
	}
	outDebug, outInfo, outWarn, outError := resolveOutputs(
		l.OutputDebug, l.OutputInfo, l.OutputWarn, l.OutputError,
	)
	st := &loggerState{}
	st.levelVar.Set(l.Level.SlogLevel())
	st.snap.Store(&stateSnapshot{
		gen:      1,
		level:    l.Level,
		outDebug: outDebug,
		outInfo:  outInfo,
		outWarn:  outWarn,
		outError: outError,
		handler:  WrapHandler(l.Handler),
	})
	l.state.Store(st)
	return st
}

func (l *Logger) resolve() *resolvedLogger {
	st := l.ensureState()
	snap := st.snap.Load()
	if r := l.resolved.Load(); r != nil && r.gen == snap.gen {
		return r
	}
	return l.rebuildResolved(st, snap)
}

func (l *Logger) rebuildResolved(st *loggerState, snap *stateSnapshot) *resolvedLogger {
	effectiveLevel := snap.level
	if len(snap.namespaceLevels) > 0 {
		found := false
		for i := len(l.namespaces); i > 0; i-- {
			if override, ok := snap.namespaceLevels[strings.Join(l.namespaces[:i], " / ")]; ok {
				effectiveLevel = override
				found = true
				break
			}
			if override, ok := snap.namespaceLevels[l.namespaces[i-1]]; ok {
				effectiveLevel = override
				found = true
				break
			}
		}
		if !found && l.Prefix != "" {
			if override, ok := snap.namespaceLevels[l.Prefix]; ok {
				effectiveLevel = override
			}
		}
	}

	var rootHandler slog.Handler
	rootIsConsole := snap.handler == nil
	if !rootIsConsole {
		rootHandler = l.withRecordMeta(snap.handler, true)
	} else {
		outDebug, outInfo, outWarn, outError := resolveOutputs(snap.outDebug, snap.outInfo, snap.outWarn, snap.outError)
		ch := &ConsoleHandler{
			mu:          &st.writeMu,
			level:       effectiveLevel,
			prefix:      l.Prefix,
			suffix:      l.Suffix,
			outputTime:  l.OutputTime,
			timeFormat:  "2006-01-02 15:04:05",
			wrapPrefix:  l.WrapPrefix,
			outputDebug: outDebug,
			outputInfo:  outInfo,
			outputWarn:  outWarn,
			outputError: outError,
		}
		rootHandler = l.withRecordMeta(WrapHandler(ch), false)
	}

	var extraHandlers []slog.Handler
	if len(snap.namespaceHandlers) > 0 {
		rawExtra := l.matchingNamespaceHandlers(snap.namespaceHandlers)
		if len(rawExtra) > 0 {
			extraHandlers = make([]slog.Handler, len(rawExtra))
			for i, eh := range rawExtra {
				extraHandlers[i] = l.withRecordMeta(eh, true)
			}
		}
	}

	r := &resolvedLogger{
		gen:            snap.gen,
		effectiveLevel: effectiveLevel,
		rootHandler:    rootHandler,
		extraHandlers:  extraHandlers,
		rootIsConsole:  rootIsConsole,
		isConsoleOnly:  rootIsConsole && len(extraHandlers) == 0,
	}
	l.resolved.Store(r)
	return r
}

// SetOutput sets the output for the given log level across this logger and all derived namespaces.
func (l *Logger) SetOutput(level LogLevel, w io.Writer) {
	st := l.ensureState()
	st.mu.Lock()
	next := *st.snap.Load()
	next.gen++
	switch level {
	case DBG:
		next.outDebug = w
		l.OutputDebug = w
	case INF:
		next.outInfo = w
		l.OutputInfo = w
	case WRN:
		next.outWarn = w
		l.OutputWarn = w
	case ERR:
		next.outError = w
		l.OutputError = w
	case OutputAll:
		next.outDebug = w
		next.outInfo = w
		next.outWarn = w
		next.outError = w
		l.OutputDebug = w
		l.OutputInfo = w
		l.OutputWarn = w
		l.OutputError = w
	}
	st.snap.Store(&next)
	st.mu.Unlock()
}

// Output returns the configured io.Writer for the given log level.
func (l *Logger) Output(level LogLevel) io.Writer {
	snap := l.ensureState().snap.Load()
	outDebug, outInfo, outWarn, outError := resolveOutputs(snap.outDebug, snap.outInfo, snap.outWarn, snap.outError)

	switch {
	case level <= DBG:
		return outDebug
	case level == INF:
		return outInfo
	case level == WRN:
		return outWarn
	default:
		return outError
	}
}

// SetLevel dynamically updates the minimum log level for this logger and all derived namespaces.
func (l *Logger) SetLevel(level LogLevel) {
	st := l.ensureState()
	st.mu.Lock()
	next := *st.snap.Load()
	next.gen++
	next.level = level
	st.levelVar.Set(level.SlogLevel())
	st.snap.Store(&next)
	st.mu.Unlock()
	l.Level = level
}

// GetLevel retrieves the effective minimum log level for this logger (respecting namespace
// and parent-namespace overrides from most specific to least specific).
func (l *Logger) GetLevel() LogLevel {
	return l.resolve().effectiveLevel
}

// SetNamespaceLevel sets a dynamic minimum log level override for a specific namespace.
func (l *Logger) SetNamespaceLevel(namespace string, level LogLevel) {
	if namespace == "" {
		l.SetLevel(level)
		return
	}
	st := l.ensureState()
	st.mu.Lock()
	prev := st.snap.Load()
	next := *prev
	next.gen++
	nextLevels := make(map[string]LogLevel, len(prev.namespaceLevels)+1)
	maps.Copy(nextLevels, prev.namespaceLevels)
	nextLevels[namespace] = level
	next.namespaceLevels = nextLevels
	st.snap.Store(&next)
	st.mu.Unlock()
}

// AddNamespaceHandler registers an additional slog.Handler (wrapped with context extraction
// and safety.IsSecretField redaction) that receives records for namespace and any of its
// sub-namespaces alongside the root handler. An empty namespace matches all records.
func (l *Logger) AddNamespaceHandler(namespace string, h slog.Handler) {
	if h == nil {
		return
	}
	st := l.ensureState()
	st.mu.Lock()
	prev := st.snap.Load()
	next := *prev
	next.gen++
	nextHandlers := make(map[string][]slog.Handler, len(prev.namespaceHandlers)+1)
	maps.Copy(nextHandlers, prev.namespaceHandlers)
	existing := prev.namespaceHandlers[namespace]
	updated := make([]slog.Handler, len(existing)+1)
	copy(updated, existing)
	updated[len(existing)] = WrapHandler(h)
	nextHandlers[namespace] = updated
	next.namespaceHandlers = nextHandlers
	st.snap.Store(&next)
	st.mu.Unlock()
}

func (l *Logger) matchingNamespaceHandlers(m map[string][]slog.Handler) []slog.Handler {
	var (
		matched []slog.Handler
		seen    []string
	)
	addKey := func(k string) {
		hs, ok := m[k]
		if !ok || len(hs) == 0 {
			return
		}
		if slices.Contains(seen, k) {
			return
		}
		seen = append(seen, k)
		matched = append(matched, hs...)
	}

	addKey("")
	for i := 1; i <= len(l.namespaces); i++ {
		addKey(strings.Join(l.namespaces[:i], " / "))
		if i > 1 {
			addKey(l.namespaces[i-1])
		}
	}
	if l.Prefix != "" {
		if strings.Contains(l.Prefix, " / ") {
			parts := strings.Split(l.Prefix, " / ")
			for i := 1; i <= len(parts); i++ {
				addKey(strings.Join(parts[:i], " / "))
			}
		} else {
			addKey(l.Prefix)
		}
	}
	return matched
}

// Copy returns a derived logger sharing live level/output/handler state with l.
func (l *Logger) Copy() *Logger {
	st := l.ensureState()
	cp := &Logger{
		Level:       l.GetLevel(),
		Prefix:      l.Prefix,
		Suffix:      l.Suffix,
		OutputTime:  l.OutputTime,
		WrapPrefix:  l.WrapPrefix,
		OutputDebug: l.OutputDebug,
		OutputInfo:  l.OutputInfo,
		OutputWarn:  l.OutputWarn,
		OutputError: l.OutputError,
		Context:     l.Context,
		Handler:     l.Handler,
		namespaces:  slices.Clone(l.namespaces),
		groups:      slices.Clone(l.groups),
		attrs:       slices.Clone(l.attrs),
	}
	cp.state.Store(st)
	return cp
}

// NameSpace returns a derived Log with label appended to its prefix/namespace,
// sharing dynamic level and output configuration with its parent.
func (l *Logger) NameSpace(label string) Log {
	child := l.Copy()
	if label == "" {
		return child
	}
	if l.Prefix != "" {
		child.Prefix = l.Prefix + " / " + label
	} else {
		child.Prefix = label
	}
	child.namespaces = append(child.namespaces, label)
	return child
}

// With returns a derived Log with structured slog key-value pairs or slog.Attr values attached.
func (l *Logger) With(args ...any) Log {
	if len(args) == 0 {
		return l
	}
	child := l.Copy()
	child.attrs = append(child.attrs, argsToAttrs(args)...)
	return child
}

// WithGroup returns a derived Log that groups subsequent structured attributes under name.
func (l *Logger) WithGroup(name string) Log {
	if name == "" {
		return l
	}
	child := l.Copy()
	child.groups = append(child.groups, name)
	return child
}

// WithContext returns a derived Log bound to ctx.
func (l *Logger) WithContext(ctx context.Context) Log {
	if ctx == nil {
		return l
	}
	child := l.Copy()
	child.Context = ctx
	return child
}

// Slog returns a *slog.Logger backed by this logger's live handler pipeline.
func (l *Logger) Slog() *slog.Logger {
	return slog.New(&loggerBridgeHandler{logger: l})
}

// Writer returns a new io.Writer that writes to the log output for the given log level.
func (l *Logger) Writer(level LogLevel) io.Writer {
	return &LogWriter{
		Logger: l.Copy(),
		Level:  level,
	}
}

// PWriter returns a new io.Writer that writes to the log output for the given log level with a prefix.
func (l *Logger) PWriter(label string, level LogLevel) io.Writer {
	return &LogWriter{
		Logger: l.NameSpace(label).(*Logger),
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

func (l *Logger) enabledResolved(ctx context.Context, level LogLevel) *resolvedLogger {
	r := l.resolve()
	if level < r.effectiveLevel {
		return nil
	}
	if r.isConsoleOnly {
		return r
	}
	slogLevel := level.SlogLevel()
	if r.rootHandler != nil && r.rootHandler.Enabled(ctx, slogLevel) {
		return r
	}
	for _, eh := range r.extraHandlers {
		if eh.Enabled(ctx, slogLevel) {
			return r
		}
	}
	return nil
}

func (l *Logger) enabled(ctx context.Context, level LogLevel) bool {
	return l.enabledResolved(ctx, level) != nil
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
	if r := l.enabledResolved(c, DBG); r != nil {
		l.emitResolved(c, r, DBG, 2, sprintArgs(args))
	}
}

func (l *Logger) Info(ctx context.Context, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if r := l.enabledResolved(c, INF); r != nil {
		l.emitResolved(c, r, INF, 2, sprintArgs(args))
	}
}

func (l *Logger) Warn(ctx context.Context, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if r := l.enabledResolved(c, WRN); r != nil {
		l.emitResolved(c, r, WRN, 2, sprintArgs(args))
	}
}

func (l *Logger) Error(ctx context.Context, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if r := l.enabledResolved(c, ERR); r != nil {
		l.emitResolved(c, r, ERR, 2, sprintArgs(args))
	}
}

func (l *Logger) Fatal(ctx context.Context, errorcode int, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if r := l.enabledResolved(c, CRIT); r != nil {
		l.emitResolved(c, r, CRIT, 2, sprintArgs(args))
	}
	os.Exit(errorcode)
}

func (l *Logger) Debugf(ctx context.Context, format string, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if r := l.enabledResolved(c, DBG); r != nil {
		l.emitResolved(c, r, DBG, 2, fmt.Sprintf(format, args...))
	}
}

func (l *Logger) Infof(ctx context.Context, format string, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if r := l.enabledResolved(c, INF); r != nil {
		l.emitResolved(c, r, INF, 2, fmt.Sprintf(format, args...))
	}
}

func (l *Logger) Warnf(ctx context.Context, format string, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if r := l.enabledResolved(c, WRN); r != nil {
		l.emitResolved(c, r, WRN, 2, fmt.Sprintf(format, args...))
	}
}

func (l *Logger) Errorf(ctx context.Context, format string, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if r := l.enabledResolved(c, ERR); r != nil {
		l.emitResolved(c, r, ERR, 2, fmt.Sprintf(format, args...))
	}
}

func (l *Logger) Fatalf(ctx context.Context, errorcode int, format string, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if r := l.enabledResolved(c, CRIT); r != nil {
		l.emitResolved(c, r, CRIT, 2, fmt.Sprintf(format, args...))
	}
	os.Exit(errorcode)
}

func (l *Logger) Log(ctx context.Context, level LogLevel, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if r := l.enabledResolved(c, level); r != nil {
		l.emitResolved(c, r, level, 2, sprintArgs(args))
	}
}

func (l *Logger) Logf(ctx context.Context, level LogLevel, format string, args ...interface{}) {
	c := l.effectiveContext(ctx)
	if r := l.enabledResolved(c, level); r != nil {
		l.emitResolved(c, r, level, 2, fmt.Sprintf(format, args...))
	}
}

func (l *Logger) WriteString(s string) (int, error) {
	c := l.effectiveContext()
	r := l.resolve()
	level := r.effectiveLevel
	if level < DBG || level > CRIT {
		level = INF
	}
	if r := l.enabledResolved(c, level); r != nil {
		l.emitResolved(c, r, level, 2, s)
	}
	return len(s), nil
}

func (l *Logger) writePrefix(level LogLevel, w io.Writer) {
	var b bytes.Buffer
	b.WriteByte('[')
	b.WriteString(level.String())
	if l.Prefix != "" {
		b.WriteString(" / ")
		b.WriteString(l.Prefix)
	}
	if l.OutputTime {
		b.WriteString(" / ")
		b.WriteString(time.Now().Format("2006-01-02 15:04:05"))
	}
	b.WriteString("]: ")

	prefix := b.String()
	if l.WrapPrefix != nil {
		prefix = l.WrapPrefix(l.effectiveContext(), level, prefix)
	}
	_, _ = w.Write([]byte(prefix))
}

func (l *Logger) writeSuffix(w io.Writer) {
	if l.Suffix != "" {
		_, _ = w.Write([]byte(" "))
		_, _ = w.Write([]byte(l.Suffix))
	}
}

func (l *Logger) emitResolved(ctx context.Context, r *resolvedLogger, level LogLevel, skip int, msg string) {
	var pc uintptr
	if !r.isConsoleOnly {
		var pcs [1]uintptr
		runtime.Callers(skip+1, pcs[:])
		pc = pcs[0]
	}
	rec := slog.NewRecord(time.Now(), level.SlogLevel(), msg, pc)
	_ = l.dispatchResolved(ctx, r, rec)
}

func (l *Logger) withRecordMeta(h slog.Handler, includeNamespace bool) slog.Handler {
	if includeNamespace && l.Prefix != "" {
		h = h.WithAttrs([]slog.Attr{slog.String("namespace", l.Prefix)})
	}
	for _, g := range l.groups {
		h = h.WithGroup(g)
	}
	if len(l.attrs) > 0 {
		h = h.WithAttrs(l.attrs)
	}
	return h
}

func (l *Logger) handleRecord(ctx context.Context, r slog.Record) error {
	if ctx == nil {
		ctx = l.effectiveContext()
	}
	return l.dispatchResolved(ctx, l.resolve(), r)
}

func (l *Logger) dispatchResolved(ctx context.Context, res *resolvedLogger, r slog.Record) error {
	if len(res.extraHandlers) == 0 {
		if res.rootIsConsole || res.rootHandler.Enabled(ctx, r.Level) {
			return res.rootHandler.Handle(ctx, r)
		}
		return nil
	}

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

	if res.rootIsConsole || res.rootHandler.Enabled(ctx, r.Level) {
		recordErr(res.rootHandler.Handle(ctx, r.Clone()))
	}

	for _, eh := range res.extraHandlers {
		if !eh.Enabled(ctx, r.Level) {
			continue
		}
		recordErr(eh.Handle(ctx, r.Clone()))
	}

	if len(extraErrs) == 0 {
		return firstErr
	}
	return errors.Join(append([]error{firstErr}, extraErrs...)...)
}

// loggerBridgeHandler exposes a *Logger as a live slog.Handler for *slog.Logger interop.
type loggerBridgeHandler struct {
	logger *Logger
}

func (b *loggerBridgeHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return b.logger.enabled(ctx, FromSlogLevel(level))
}

func (b *loggerBridgeHandler) Handle(ctx context.Context, r slog.Record) error {
	return b.logger.handleRecord(ctx, r)
}

func (b *loggerBridgeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return b
	}
	child := b.logger.Copy()
	child.attrs = append(child.attrs, attrs...)
	return &loggerBridgeHandler{logger: child}
}

func (b *loggerBridgeHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return b
	}
	child := b.logger.Copy()
	child.groups = append(child.groups, name)
	return &loggerBridgeHandler{logger: child}
}

func argsToAttrs(args []any) []slog.Attr {
	var attrs []slog.Attr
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
