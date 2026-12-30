package logger

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Nigel2392/go-django/src/core/secrets/safety"
)

// ContextExtractor extracts structured attributes from a context to attach to every
// log record handled with that context.
type ContextExtractor func(ctx context.Context) []slog.Attr

var (
	extractorsMu      sync.Mutex
	contextExtractors atomic.Pointer[[]ContextExtractor]

	consoleBufPool = sync.Pool{
		New: func() any {
			b := bytes.NewBuffer(make([]byte, 0, 256))
			return b
		},
	}
)

// RegisterContextExtractor registers a global extractor that enriches log records
// whenever a non-nil context is provided.
func RegisterContextExtractor(fn ContextExtractor) {
	if fn == nil {
		return
	}
	extractorsMu.Lock()
	var next []ContextExtractor
	if cur := contextExtractors.Load(); cur != nil {
		next = make([]ContextExtractor, len(*cur)+1)
		copy(next, *cur)
		next[len(*cur)] = fn
	} else {
		next = []ContextExtractor{fn}
	}
	contextExtractors.Store(&next)
	extractorsMu.Unlock()
}

func loadContextExtractors() []ContextExtractor {
	if p := contextExtractors.Load(); p != nil {
		return *p
	}
	return nil
}

// MiddlewareHandler wraps any slog.Handler to automatically run registered
// ContextExtractors and redact secret fields checked via safety.IsSecretField.
type MiddlewareHandler struct {
	next slog.Handler
}

// WrapHandler wraps h with context extraction and secret-field redaction.
// If h is already a *MiddlewareHandler, it is returned as-is.
func WrapHandler(h slog.Handler) slog.Handler {
	if h == nil {
		return nil
	}
	if existing, ok := h.(*MiddlewareHandler); ok {
		return existing
	}
	return &MiddlewareHandler{next: h}
}

func (m *MiddlewareHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return m.next.Enabled(ctx, level)
}

func (m *MiddlewareHandler) Handle(ctx context.Context, r slog.Record) error {
	ext := loadContextExtractors()
	ctxAttrs := ContextAttrs(ctx)
	if r.NumAttrs() == 0 && len(ctxAttrs) == 0 && (ctx == nil || len(ext) == 0) {
		return m.next.Handle(ctx, r)
	}
	clean := slog.NewRecord(r.Time, r.Level, r.Message, r.PC)
	if len(ctxAttrs) > 0 {
		clean.AddAttrs(ctxAttrs...)
	}
	if r.NumAttrs() > 0 {
		r.Attrs(func(a slog.Attr) bool {
			clean.AddAttrs(redactAttr(ctx, a))
			return true
		})
	}
	if ctx != nil {
		for _, fn := range ext {
			if extracted := fn(ctx); len(extracted) > 0 {
				for _, a := range extracted {
					clean.AddAttrs(redactAttr(ctx, a))
				}
			}
		}
	}
	return m.next.Handle(ctx, clean)
}

func (m *MiddlewareHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return m
	}
	ctx := context.Background()
	redacted := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		redacted[i] = redactAttr(ctx, a)
	}
	return &MiddlewareHandler{next: m.next.WithAttrs(redacted)}
}

func (m *MiddlewareHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return m
	}
	return &MiddlewareHandler{next: m.next.WithGroup(name)}
}

func redactAttr(ctx context.Context, a slog.Attr) slog.Attr {
	a.Value = a.Value.Resolve()
	if ctx == nil {
		ctx = context.Background()
	}
	if a.Value.Kind() == slog.KindGroup {
		group := a.Value.Group()
		cleaned := make([]slog.Attr, len(group))
		for i, child := range group {
			cleaned[i] = redactAttr(ctx, child)
		}
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(cleaned...)}
	}
	if a.Key != "" && safety.IsSecretField(ctx, a.Key) {
		return slog.String(a.Key, "REDACTED")
	}
	return a
}

// ConsoleOptions configures ConsoleHandler.
type ConsoleOptions struct {
	Level       slog.Leveler
	Prefix      string
	Suffix      string
	OutputTime  bool
	TimeFormat  string
	WrapPrefix  func(context.Context, LogLevel, string) string
	Output      io.Writer
	OutputDebug io.Writer
	OutputInfo  io.Writer
	OutputWarn  io.Writer
	OutputError io.Writer
}

type consoleGroup struct {
	name  string
	attrs []slog.Attr
}

// ConsoleHandler is a human-readable slog.Handler implementing go-django's
// bracketed prefix format with optional ANSI coloring and structured key=value attrs.
type ConsoleHandler struct {
	mu          *sync.Mutex
	level       slog.Leveler
	prefix      string
	suffix      string
	outputTime  bool
	timeFormat  string
	wrapPrefix  func(context.Context, LogLevel, string) string
	outputDebug io.Writer
	outputInfo  io.Writer
	outputWarn  io.Writer
	outputError io.Writer

	groups []consoleGroup
	attrs  []slog.Attr
}

// NewConsoleHandler creates a new slog.Handler formatting records for console output.
func NewConsoleHandler(opts ConsoleOptions) *ConsoleHandler {
	lvl := opts.Level
	if lvl == nil {
		lvl = INF
	}
	tf := opts.TimeFormat
	if tf == "" {
		tf = "2006-01-02 15:04:05"
	}

	outDebug := opts.OutputDebug
	outInfo := opts.OutputInfo
	outWarn := opts.OutputWarn
	outError := opts.OutputError
	if opts.Output != nil {
		if outDebug == nil {
			outDebug = opts.Output
		}
		if outInfo == nil {
			outInfo = opts.Output
		}
		if outWarn == nil {
			outWarn = opts.Output
		}
		if outError == nil {
			outError = opts.Output
		}
	}
	outDebug, outInfo, outWarn, outError = resolveOutputs(outDebug, outInfo, outWarn, outError)

	return &ConsoleHandler{
		mu:          &sync.Mutex{},
		level:       lvl,
		prefix:      opts.Prefix,
		suffix:      opts.Suffix,
		outputTime:  opts.OutputTime,
		timeFormat:  tf,
		wrapPrefix:  opts.WrapPrefix,
		outputDebug: outDebug,
		outputInfo:  outInfo,
		outputWarn:  outWarn,
		outputError: outError,
	}
}

func resolveOutputs(outDebug, outInfo, outWarn, outError io.Writer) (io.Writer, io.Writer, io.Writer, io.Writer) {
	if outDebug == nil {
		outDebug = io.Discard
	}
	if outInfo == nil {
		outInfo = outDebug
	}
	if outWarn == nil {
		outWarn = outInfo
	}
	if outError == nil {
		outError = outWarn
	}
	return outDebug, outInfo, outWarn, outError
}

func (h *ConsoleHandler) outputFor(level LogLevel) io.Writer {
	switch {
	case level <= DBG:
		return h.outputDebug
	case level == INF:
		return h.outputInfo
	case level == WRN:
		return h.outputWarn
	default:
		return h.outputError
	}
}

func (h *ConsoleHandler) Enabled(_ context.Context, level slog.Level) bool {
	minLevel := slog.LevelInfo
	if h.level != nil {
		minLevel = h.level.Level()
	}
	return level >= minLevel
}

func (h *ConsoleHandler) Handle(ctx context.Context, r slog.Record) error {
	if ctx == nil {
		ctx = context.Background()
	}
	lvl := FromSlogLevel(r.Level)
	out := h.outputFor(lvl)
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

	h.formatPrefix(b, ctx, lvl, r.Time)
	b.WriteString(r.Message)

	var prefix string
	for _, g := range h.groups {
		for _, a := range g.attrs {
			appendAttr(b, prefix, a)
		}
		if g.name != "" {
			prefix += g.name + "."
		}
	}
	for _, a := range h.attrs {
		appendAttr(b, prefix, a)
	}
	if r.NumAttrs() > 0 {
		r.Attrs(func(a slog.Attr) bool {
			appendAttr(b, prefix, a)
			return true
		})
	}

	if h.suffix != "" {
		b.WriteByte(' ')
		b.WriteString(h.suffix)
	}
	b.WriteByte('\n')

	h.mu.Lock()
	_, err := out.Write(b.Bytes())
	h.mu.Unlock()
	return err
}

func (h *ConsoleHandler) formatPrefix(b *bytes.Buffer, ctx context.Context, level LogLevel, ts time.Time) {
	formatConsolePrefix(b, ctx, level, h.prefix, h.outputTime, h.timeFormat, h.wrapPrefix, ts)
}

func formatConsolePrefix(
	b *bytes.Buffer,
	ctx context.Context,
	level LogLevel,
	prefix string,
	outputTime bool,
	timeFormat string,
	wrapPrefix func(context.Context, LogLevel, string) string,
	ts time.Time,
) {
	if wrapPrefix == nil {
		b.WriteByte('[')
		b.WriteString(level.String())
		if prefix != "" {
			b.WriteString(" / ")
			b.WriteString(prefix)
		}
		if outputTime {
			if ts.IsZero() {
				ts = time.Now()
			}
			b.WriteString(" / ")
			var tsBuf [64]byte
			b.Write(ts.AppendFormat(tsBuf[:0], timeFormat))
		}
		b.WriteString("]: ")
		return
	}

	var stackBuf [128]byte
	pb := append(stackBuf[:0], '[')
	pb = append(pb, level.String()...)
	if prefix != "" {
		pb = append(pb, " / "...)
		pb = append(pb, prefix...)
	}
	if outputTime {
		if ts.IsZero() {
			ts = time.Now()
		}
		pb = append(pb, " / "...)
		pb = ts.AppendFormat(pb, timeFormat)
	}
	pb = append(pb, "]: "...)
	b.WriteString(wrapPrefix(ctx, level, string(pb)))
}

func (h *ConsoleHandler) clone() *ConsoleHandler {
	cp := *h
	cp.groups = slices.Clone(h.groups)
	cp.attrs = slices.Clone(h.attrs)
	return &cp
}

func (h *ConsoleHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	cp := h.clone()
	cp.attrs = append(cp.attrs, attrs...)
	return cp
}

func (h *ConsoleHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	cp := h.clone()
	cp.groups = append(cp.groups, consoleGroup{name: name, attrs: cp.attrs})
	cp.attrs = nil
	return cp
}

// WithNamespace returns a derived ConsoleHandler with label appended to the prefix.
func (h *ConsoleHandler) WithNamespace(label string) *ConsoleHandler {
	if label == "" {
		return h
	}
	cp := h.clone()
	if cp.prefix != "" {
		cp.prefix = cp.prefix + " / " + label
	} else {
		cp.prefix = label
	}
	return cp
}

func appendAttr(b *bytes.Buffer, groupPrefix string, a slog.Attr) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}
	if a.Value.Kind() == slog.KindGroup {
		sub := a.Value.Group()
		if len(sub) == 0 {
			return
		}
		nextPrefix := groupPrefix
		if a.Key != "" {
			nextPrefix += a.Key + "."
		}
		for _, child := range sub {
			appendAttr(b, nextPrefix, child)
		}
		return
	}

	b.WriteByte(' ')
	b.WriteString(groupPrefix)
	b.WriteString(a.Key)
	b.WriteByte('=')
	appendAttrValue(b, a.Value)
}

func appendAttrValue(b *bytes.Buffer, v slog.Value) {
	var tmp [64]byte
	switch v.Kind() {
	case slog.KindString:
		s := v.String()
		if needsQuotes(s) {
			b.Write(strconv.AppendQuote(tmp[:0], s))
		} else {
			b.WriteString(s)
		}
	case slog.KindInt64:
		b.Write(strconv.AppendInt(tmp[:0], v.Int64(), 10))
	case slog.KindUint64:
		b.Write(strconv.AppendUint(tmp[:0], v.Uint64(), 10))
	case slog.KindFloat64:
		b.Write(strconv.AppendFloat(tmp[:0], v.Float64(), 'g', -1, 64))
	case slog.KindBool:
		b.Write(strconv.AppendBool(tmp[:0], v.Bool()))
	case slog.KindDuration:
		b.WriteString(v.Duration().String())
	case slog.KindTime:
		b.Write(v.Time().AppendFormat(tmp[:0], time.RFC3339))
	default:
		s := fmt.Sprint(v.Any())
		if needsQuotes(s) {
			b.Write(strconv.AppendQuote(tmp[:0], s))
		} else {
			b.WriteString(s)
		}
	}
}

func needsQuotes(s string) bool {
	if s == "" {
		return true
	}
	for _, r := range s {
		if r <= ' ' || r == '"' || r == '=' {
			return true
		}
	}
	return false
}
