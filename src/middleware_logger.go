package django

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	djangoCtx "github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/mux/v2/hosts"
	"github.com/google/uuid"
)

func init() {
	logger.RegisterContextExtractor(func(ctx context.Context) []slog.Attr {
		if info, ok := djangoCtx.RequestInfoFromContext(ctx); ok {
			return []slog.Attr{slog.Any("request", info)}
		}
		return nil
	})
}

func attachRequestInfo(r *http.Request, ip string) (*http.Request, djangoCtx.RequestInfo) {
	info := djangoCtx.RequestInfo{
		ID:     uuid.NewString(),
		IP:     ip,
		Method: r.Method,
		Path:   r.URL.Path,
	}
	return r.WithContext(djangoCtx.WithRequestInfo(r.Context(), info)), info
}

// loggerMiddleware attaches djangoCtx.RequestInfo (UUID, IP, method, path) onto r.Context()
// for all downstream code and log calls, and logs completed HTTP requests under the "HTTP"
// namespace when APPVAR_ROUTE_LOGGING_ENABLED is true.
func (a *Application) loggerMiddleware(next http.Handler) http.Handler {
	var (
		loggingEnabled = djangoapps.CONFIG.Get(APPVAR_ROUTE_LOGGING_ENABLED,
			djangoapps.CONFIG.Get(APPVAR_DEBUG, true),
		)
		proxied = djangoapps.CONFIG.Get(APPVAR_REQUESTS_PROXIED, false)
	)
	if !loggingEnabled {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r, _ = attachRequestInfo(r, hosts.GetIP(r, proxied))
			next.ServeHTTP(w, r)
		})
	}

	var log = a.Log.NameSpace("HTTP")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var (
			startTime  = time.Now()
			isStatic   = static.Request(r)
			logLevel   = logger.INF
			remoteAddr = hosts.GetIP(r, proxied)
			origCtx    = r.Context()
		)
		if isStatic {
			logLevel = logger.DBG
		}

		reqWithInfo, info := attachRequestInfo(r, remoteAddr)
		next.ServeHTTP(w, reqWithInfo)

		if isStatic && (!djangoapps.CONFIG.Get(APPVAR_DEBUG, true) || !djangoapps.CONFIG.Get(APPVAR_STATIC_ROUTE_LOGGING_ENABLED, false)) {
			return
		}
		if logLevel < log.GetLevel() {
			return
		}

		var (
			timeTaken = time.Since(startTime)
			pathBuf   = new(strings.Builder)
		)

		pathBuf.WriteString(r.URL.Path)
		if r.URL.RawQuery != "" {
			pathBuf.WriteByte('?')
			pathBuf.WriteString(r.URL.RawQuery)
		}
		path := pathBuf.String()

		if l, ok := a.Log.(*logger.Logger); ok && l.Handler != nil {
			reqLog := log.With(
				slog.String("request_id", info.ID),
				slog.String("method", r.Method),
				slog.String("path", path),
				slog.String("ip", remoteAddr),
				slog.Duration("duration", timeTaken),
			)
			if isStatic {
				reqLog = reqLog.With(slog.Bool("static", true))
			}
			reqLog.Logf(origCtx, logLevel, "%s %s", r.Method, path)
			return
		}

		log.Logf(
			origCtx,
			logLevel,
			"%s %s %s %s",
			logger.Colorize(origCtx, method_color, r.Method),
			colorizeTimeTaken(origCtx, timeTaken),
			remoteAddr,
			path,
		)
	})
}

// colorizeTimeTaken colorizes the time taken based on the time taken.
//
// The longer the time taken, the more red the color, starting from green.
func colorizeTimeTaken(ctx context.Context, t time.Duration) string {
	switch {
	case t < time.Millisecond*150:
		return logger.Colorize(ctx, logger.CMD_Green, t)
	case t < time.Millisecond*600:
		return logger.Colorize(ctx, logger.CMD_Yellow, t)
	default:
		return logger.Colorize(ctx, logger.CMD_Red, t)
	}
}
