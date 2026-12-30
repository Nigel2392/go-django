package ctx

import (
	gocontext "context"
	"log/slog"
)

type requestInfoKey struct{}

// RequestInfo holds an immutable snapshot of incoming HTTP request metadata
// (safe to carry across goroutines and pass to downstream services/suppliers).
type RequestInfo struct {
	ID     string
	IP     string
	Method string
	Path   string
}

// LogValue implements slog.LogValuer so RequestInfo logs as a structured "request" group.
func (r RequestInfo) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("id", r.ID),
		slog.String("ip", r.IP),
		slog.String("method", r.Method),
		slog.String("path", r.Path),
	)
}

type requestInfoContext struct {
	gocontext.Context
	info RequestInfo
}

func (c *requestInfoContext) Value(key any) any {
	if key == (requestInfoKey{}) {
		return c.info
	}
	return c.Context.Value(key)
}

// WithRequestInfo attaches info onto ctx so downstream code (suppliers, PSPs,
// audit logs, and the logger) can retrieve it via RequestInfoFromContext.
func WithRequestInfo(ctx gocontext.Context, info RequestInfo) gocontext.Context {
	if ctx == nil {
		ctx = gocontext.Background()
	}
	return &requestInfoContext{
		Context: ctx,
		info:    info,
	}
}

// RequestInfoFromContext extracts RequestInfo previously attached with WithRequestInfo.
func RequestInfoFromContext(ctx gocontext.Context) (RequestInfo, bool) {
	if ctx == nil {
		return RequestInfo{}, false
	}
	if rc, ok := ctx.(*requestInfoContext); ok {
		return rc.info, true
	}
	info, ok := ctx.Value(requestInfoKey{}).(RequestInfo)
	return info, ok
}
