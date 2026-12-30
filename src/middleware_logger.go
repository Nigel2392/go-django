package django

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/mux/v2/hosts"
)

// loggerMiddleware logs HTTP requests using the "HTTP" namespace with structured slog attributes
// (method, path, ip, duration, and static) and attaches a request-scoped logger onto r.Context().
//
// If APPVAR_ROUTE_LOGGING_ENABLED is false, next is returned directly with zero per-request overhead.
func (a *Application) loggerMiddleware(next http.Handler) http.Handler {
	var loggingEnabled = djangoapps.CONFIG.Get(APPVAR_ROUTE_LOGGING_ENABLED,
		djangoapps.CONFIG.Get(APPVAR_DEBUG, true),
	)
	if !loggingEnabled {
		return next
	}

	var log = a.Log.NameSpace("HTTP")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var (
			startTime = time.Now()
			isStatic  = static.Request(r)
			logLevel  = logger.INF
		)
		if isStatic {
			logLevel = logger.DBG
		}

		next.ServeHTTP(w, r)

		if isStatic && (!djangoapps.CONFIG.Get(APPVAR_DEBUG, true) || !djangoapps.CONFIG.Get(APPVAR_STATIC_ROUTE_LOGGING_ENABLED, false)) {
			return
		}
		if logLevel < log.GetLevel() {
			return
		}

		var (
			ctx        = r.Context()
			timeTaken  = time.Since(startTime)
			remoteAddr = hosts.GetIP(
				r, djangoapps.CONFIG.Get(
					APPVAR_REQUESTS_PROXIED, false,
				),
			)
			pathBuf = new(strings.Builder)
		)

		pathBuf.WriteString(r.URL.Path)
		if r.URL.RawQuery != "" {
			pathBuf.WriteByte('?')
			pathBuf.WriteString(r.URL.RawQuery)
		}
		path := pathBuf.String()

		if l, ok := a.Log.(*logger.Logger); ok && l.Handler != nil {
			reqLog := log.With(
				slog.String("method", r.Method),
				slog.String("path", path),
				slog.String("ip", remoteAddr),
				slog.Duration("duration", timeTaken),
			)
			if isStatic {
				reqLog = reqLog.With(slog.Bool("static", true))
			}
			reqLog.Logf(ctx, logLevel, "%s %s", r.Method, path)
			return
		}

		log.Logf(
			ctx,
			logLevel,
			"%s %s %s %s",
			logger.Colorize(ctx, method_color, r.Method),
			colorizeTimeTaken(ctx, timeTaken),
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
