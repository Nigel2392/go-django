# `logger` (`github.com/Nigel2392/go-django/src/core/logger`)

`slog`-backed, context-first logging for `go-django` with dynamic log levels, per-namespace level overrides, structured fields & groups, request-scoped context loggers, global context extractors, automatic secret redaction via `src/core/secrets/safety`, and pluggable `log/slog.Handler` backends.

---

## Architecture Flowcharts

### Logger Building &amp; Namespace Tree

```mermaid
flowchart TD
    S1["django.Configure(APPVAR_LOG_*) / logger.New(handler, opts...) / &amp;logger.Logger{...}"] --> R["Root *Logger node (level, outputs/handler, children map)"]
    R --> G["logger.Setup(root) -> atomic globalLogger + slog.SetDefault(root.Slog())"]

    R --> NS1["NameSpace('shop') / SetNamespaceLevel('shop', DBG) / AddNamespaceHandler('shop', h)"]
    NS1 --> C1["Cached child *Logger node ('django / shop', parent -> root)"]
    C1 --> NS2["NameSpace('payments') / SetNamespaceLevel('shop / payments', ERR)"]
    NS2 --> C2["Cached child *Logger node ('django / shop / payments', parent -> shop)"]

    C1 -. "Repeated NameSpace('shop') call" .-> C1
    C2 -. "With(attrs...) / WithGroup(g) / WithContext(ctx) / IntoContext(ctx, l)" .-> SC["Ephemeral *scopedLogger (embeds context.Context, base -> *Logger, pre-redacted attrs)"]
```

### Runtime Log Dispatch

```mermaid
flowchart TD
    A["Caller: logger.Infof(ctx, ...) / log.With(...).Warn(ctx, ...) / slog.InfoContext(ctx, ...)"] --> B{"ctx.(*scopedLogger)?"}
    B -- "Yes (0 allocs)" --> C["*scopedLogger (base -> *Logger tree node + ctx + attrs)"]
    B -- "No" --> D["ctx.Value lookup or Global Default() *Logger"]
    C --> E["Walk node -> parent -> root: first atomic level >= 0"]
    D --> E
    E -- "level < effectiveLevel" --> F["Drop immediately (before fmt.Sprint / fmt.Sprintf)"]
    E -- "enabled" --> G["Build slog.Record (time, level, msg, pc=0)"]
    G --> H{"Root custom slog.Handler?"}
    H -- "No (default)" --> I["writeConsole (pooled bytes.Buffer, live root outputs, ContextExtractors, redactAttr)"]
    H -- "Yes" --> J["prepareSlogRecord (inline stack attrs, ContextExtractors, redactAttr) -> root handler"]
    G --> K["Walk node -> parent -> root: atomic extraHandlers"]
    K -- "non-empty" --> L["Fan-out preparedRec.Clone() to each enabled ancestor slog.Handler"]
```

## Table of Contents

1. [Core Logging (`ctx`-first)](#1-core-logging-ctx-first)
2. [Structured Attributes &amp; Groups](#2-structured-attributes--groups)
3. [Context Propagation &amp; Context Extractors](#3-context-propagation--context-extractors)
4. [Dynamic Levels &amp; Per-Namespace Overrides](#4-dynamic-levels--per-namespace-overrides)
5. [Pluggable `log/slog.Handler` Backends](#5-pluggable-logsloghandler-backends)
6. [`*slog.Logger` Interop](#6-sloglogger-interop)
7. [Automatic Secret Redaction (`safety`)](#7-automatic-secret-redaction-safety)
8. [`io.Writer` Adapters (`Writer` / `PWriter`)](#8-iowriter-adapters-writer--pwriter)
9. [ANSI Color Helpers](#9-ansi-color-helpers)
10. [Complete API Reference](#10-complete-api-reference)

---

## 1. Core Logging (`ctx`-first)

Every logging call takes `context.Context` as its first argument. If `ctx` is `nil`, it safely falls back to the logger's bound `Context` or `context.Background()`.

```go
logger.Debug(ctx, "raw debug")
logger.Info(ctx, "started")
logger.Warn(ctx, "retrying")
logger.Error(ctx, "failed")
logger.Fatal(ctx, 1, "unrecoverable") // logs CRIT and calls os.Exit(1)

logger.Debugf(ctx, "loading product %s", slug)
logger.Infof(ctx, "order %s created", orderID)
logger.Warnf(ctx, "payment refresh failed: %v", err)
logger.Errorf(ctx, "provider error: %v", err)
logger.Fatalf(ctx, 1, "startup failed: %v", err)
logger.Logf(ctx, logger.INF, "custom level: %d", count)
```

Package-level functions (`logger.Infof(ctx, ...)`, etc.) automatically resolve any request-scoped logger stored on `ctx` via `logger.IntoContext`, falling back to `logger.Default()`.

---

## 2. Structured Attributes & Groups

Attach structured `slog` key-value pairs or `slog.Attr` values with `With`, and nest attributes with `WithGroup`:

```go
log := logger.Ctx(ctx).
    NameSpace("checkout").
    With("order_id", orderID, "payment_id", paymentID)

log.Infof(ctx, "payment reconciled")
// Console: [INFO / django / checkout / 2026-12-30 01:30:00]: payment reconciled order_id=... payment_id=...
// JSON:    {"time":"...","level":"INFO","msg":"payment reconciled","namespace":"django / checkout","order_id":"...","payment_id":"..."}

// Grouping:
log.WithGroup("http").
    With("status", 200, "duration", dur).
    Infof(ctx, "request complete")
// Console: ... http.status=200 http.duration=42ms
```

---

## 3. Context Propagation & Context Extractors

### Request-scoped loggers (`IntoContext` / `FromContext` / `Ctx`)

Attach a pre-enriched logger to `ctx` (e.g. in HTTP middleware) so every downstream `logger.Infof(ctx, ...)` or `logger.Ctx(ctx)` automatically includes its namespace and fields:

```go
func RequestLoggerMiddleware(next http.Handler) http.Handler {
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        reqLog := logger.NameSpace("http").With(
            "ip", r.RemoteAddr,
            "method", r.Method,
            "path", r.URL.Path,
        )
        r = r.WithContext(logger.IntoContext(r.Context(), reqLog))
        next.ServeHTTP(w, r)
    })
}

// Anywhere downstream with r.Context():
logger.Infof(r.Context(), "handling checkout")
```

### Ambient Context Attributes (`ContextWithAttrs` / `ContextAttrs`)

Attach pre-redacted attributes to `ctx` without changing the logger's namespace — every downstream log call receiving `ctx` (`logger.Info`, `logger.NameSpace("SQL")`, `logger.Ctx(ctx)`, `slog.InfoContext`) automatically includes them:

```go
ctx = logger.ContextWithAttrs(ctx, "request_id", reqID, "table", "orders")
logger.NameSpace("SQL").Debugf(ctx, "SELECT * FROM orders")
// Includes request_id=... table=orders while keeping namespace "django / SQL"
```

### Global Context Extractors (`RegisterContextExtractor`)

Register extractors once at startup to automatically attach attributes from `ctx` to **every** log record (console, JSON, and `*slog.Logger` calls alike):

```go
logger.RegisterContextExtractor(func(ctx context.Context) []slog.Attr {
    var attrs []slog.Attr
    if tag := trans.LocaleFromContext(ctx); tag != trans.Und {
        attrs = append(attrs, slog.String("locale", tag.String()))
    }
    if reqID, ok := ctx.Value(requestIDKey{}).(string); ok && reqID != "" {
        attrs = append(attrs, slog.String("request_id", reqID))
    }
    return attrs
})
```

---

## 4. Dynamic Levels & Per-Namespace Overrides

`*Logger` nodes form a statically built namespace tree (`root → "shop" → "payments"`). Repeated `NameSpace(...)` calls reuse the existing node with zero allocations, and level lookups simply walk `node → parent → root` reading an atomic `int32`:

```go
// Global level change (updates root + all inheriting descendants):
logger.SetLevel(logger.INF)

// Per-namespace overrides (updates the exact tree node; descendants inherit it):
logger.SetNamespaceLevel("SQL", logger.WRN)              // silence noisy SQL debug logs
logger.SetNamespaceLevel("trans", logger.ERR)            // only log translation errors
logger.SetNamespaceLevel("shop", logger.DBG)             // enable debug for shop & all sub-namespaces
logger.SetNamespaceLevel("shop / payments", logger.INF)  // override just payments back to INFO
```

### Log Levels

| Constant             | Value   | `slog.Level`                 | `String()`   |
| -------------------- | ------- | ------------------------------ | -------------- |
| `logger.DBG`       | `0`   | `slog.LevelDebug` (`-4`)   | `"DEBUG"`    |
| `logger.INF`       | `1`   | `slog.LevelInfo` (`0`)     | `"INFO"`     |
| `logger.WRN`       | `2`   | `slog.LevelWarn` (`4`)     | `"WARN"`     |
| `logger.ERR`       | `3`   | `slog.LevelError` (`8`)    | `"ERROR"`    |
| `logger.CRIT`      | `100` | `slog.LevelError+4` (`12`) | `"CRITICAL"` |
| `logger.OutputAll` | `-1`  | *(used with `SetOutput`)*  | —             |

`LogLevel` implements `slog.Leveler`, `driver.Valuer`, and `sql.Scanner`, and provides `SlogLevel()`, `FromSlogLevel(slog.Level)`, `LT(other)`, and `ParseLogLevel(string)`.

---

## 5. Pluggable `log/slog.Handler` Backends

Any `log/slog.Handler` (stdlib JSON/Text, `slog.NewMultiHandler`, OTel `otelslog`, file rotation, etc.) can back `logger`. `New` and `SetupSlog` automatically wrap custom handlers with `WrapHandler` (context extractors + `safety.IsSecretField` redaction).

### JSON output

```go
logger.SetupSlog(
    slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}),
    logger.WithLevel(logger.INF),
    logger.WithPrefix("gamecards"),
    logger.WithNamespaceLevel("SQL", logger.WRN),
)
```

### Configuring via `django.Configure(...)` Root Settings

You can configure logging directly in `django.Configure(...)` without constructing a `logger.Logger` manually:

```go
shopLogFile, _ := os.OpenFile("shop.jsonl", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)

app := django.App(
    django.Configure(map[string]any{
        django.APPVAR_LOG_LEVEL:  logger.INF,
        django.APPVAR_LOG_PREFIX: "myapp",
        django.APPVAR_LOG_OUTPUT: os.Stdout, // default console output (ignored if APPVAR_LOG_HANDLER is set)
        // Optional: replace the root handler globally (e.g. JSON to stdout):
        // django.APPVAR_LOG_HANDLER: slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}),
        django.APPVAR_LOG_NAMESPACE_LEVELS: map[string]logger.LogLevel{
            "SQL":  logger.WRN,
            "shop": logger.DBG,
        },
        // Fan-out specific namespaces (and their sub-namespaces) to extra slog.Handlers
        // alongside the root console/custom handler:
        django.APPVAR_LOG_NAMESPACE_HANDLERS: map[string]slog.Handler{
            "shop": slog.NewJSONHandler(shopLogFile, &slog.HandlerOptions{Level: slog.LevelDebug}),
        },
        // Optional: log SQL queries taking >= 200ms at WARN level:
        django.APPVAR_LOG_SQL_SLOW_THRESHOLD: 200 * time.Millisecond,
    }),
)
```

### Per-Namespace Output Fan-Out (`AddNamespaceHandler` / `WithNamespaceHandler`)

Attach additional `slog.Handler` sinks to specific namespaces without affecting the root output. Handlers match hierarchically — registering `"shop"` also captures `"shop / payments"`, `"shop / checkout"`, etc., and each added handler is automatically wrapped with `WrapHandler` (context extractors + `safety.IsSecretField` redaction):

```go
// Everything logs to console regularly, while "shop" (+ sub-namespaces) also writes JSON to shop.jsonl
// and "shop / payments" additionally writes JSON to payments.jsonl:
logger.AddNamespaceHandler("shop", slog.NewJSONHandler(shopFile, &slog.HandlerOptions{Level: slog.LevelDebug}))
logger.AddNamespaceHandler("shop / payments", slog.NewJSONHandler(paymentsFile, &slog.HandlerOptions{Level: slog.LevelInfo}))
```

Or via `django.AppLogger(...)` for full custom construction:

```go
app := django.App(
    django.AppLogger(logger.New(
        slog.NewJSONHandler(os.Stdout, nil),
        logger.WithLevel(logger.INF),
        logger.WithPrefix("gamecards"),
        logger.WithNamespaceHandler("shop", slog.NewJSONHandler(shopFile, nil)),
    )),
)
```

### Fan-out to Console + JSON file (`slog.NewMultiHandler`)

```go
console := logger.NewConsoleHandler(logger.ConsoleOptions{
    Level:      logger.INF,
    Prefix:     "django",
    OutputTime: true,
    Output:     os.Stdout,
    WrapPrefix: logger.ColoredLogWrapper,
})
jsonFile := slog.NewJSONHandler(logFile, &slog.HandlerOptions{Level: slog.LevelDebug})

logger.SetupSlog(
    slog.NewMultiHandler(console, jsonFile),
    logger.WithLevel(logger.DBG),
)
```

### Direct `&logger.Logger{...}` struct (ConsoleHandler default)

```go
l := &logger.Logger{
    Level:       logger.INF,
    Prefix:      "django",
    OutputTime:  true,
    OutputDebug: os.Stdout,
    OutputInfo:  os.Stdout,
    OutputWarn:  os.Stdout,
    OutputError: os.Stderr,
    WrapPrefix:  logger.ColoredLogWrapper,
}
logger.Setup(l)
```

---

## 6. `*slog.Logger` Interop

- `logger.Setup(l)` and `logger.SetupSlog(h, ...)` automatically call `slog.SetDefault(l.Slog())`, so any stdlib or third-party code calling `slog.InfoContext(ctx, ...)` flows through `go-django`'s handler, redaction, and context extractors.
- Pass a namespaced `*slog.Logger` directly to third-party packages:

```go
// Third-party SDK accepting *slog.Logger:
epay.WithLogger(logger.NameSpace("epay").Slog())

// Request-scoped *slog.Logger:
sl := logger.Slog(ctx)
sl.InfoContext(ctx, "payment synced", "order_id", orderID)
```

---

## 7. Automatic Secret Redaction (`safety`)

`MiddlewareHandler` (applied automatically by `WrapHandler`, `New`, `SetupSlog`, and the default `ConsoleHandler`) checks every structured attribute key against `safety.IsSecretField(ctx, key)`:

- Matching leaf attributes (e.g. `password`, `api_token`, `secret`, `pin`, `token`, `auth_token`, `session_id`, `csrf_token`, etc.) are replaced with `"REDACTED"`.
- Nested `slog.Group` values are traversed recursively so secrets inside groups are redacted while non-secret sibling fields stay intact.
- Extend detection globally with `safety.RegisterChecker(func(ctx context.Context, fieldName string) bool { ... })`.

---

## 8. `io.Writer` Adapters (`Writer` / `PWriter`)

Bridge APIs expecting an `io.Writer` (e.g. `net/http.Server.ErrorLog`, `exec.Cmd.Stderr`):

```go
w := logger.Writer(logger.ERR)
pw := logger.PWriter("http-server", logger.WRN)
srv := &http.Server{ErrorLog: stdlog.New(pw, "", 0)}
```

`LogWriter` checks the live logger level before writing and serializes writes with the logger's mutex.

---

## 9. ANSI Color Helpers

Defined in `wrappers.go`:

- `SUPPORTS_COLORS_DEFAULT` (default `true`)
- `SupportsColors(ctx) bool` / `WithSupportsColors(ctx, bool) context.Context`
- `Colorize(ctx, color, s) string` / `FColorize(ctx, w, color, s) (int, error)`
- `ColoredLogWrapper(ctx, level, prefix) string` (applied once to the console prefix)
- Color constants: `CMD_Green`, `CMD_Cyan`, `CMD_Yellow`, `CMD_Red`, `CMD_Bold`, `CMD_Reset`

---

## 10. Complete API Reference

### Global Functions (`global.go`)

- `Default() Log` — active global logger (never `nil`)
- `Setup(l Log)` — atomically sets global logger and calls `slog.SetDefault(l.Slog())`
- `SetupSlog(handler slog.Handler, opts ...Option) Log` — builds a `Logger` from `handler` and installs it globally
- `IntoContext(ctx, l) context.Context` — stores `l` on `ctx`
- `FromContext(ctx) Log` / `Ctx(ctx) Log` — retrieves logger from `ctx` (bound to `ctx`), or `Default().WithContext(ctx)`
- `ContextWithAttrs(ctx, args...) context.Context` / `ContextAttrs(ctx) []slog.Attr` — attaches/reads pre-redacted ambient attrs on `ctx` without altering namespaces
- `Slog(ctx ...context.Context) *slog.Logger` — returns `*slog.Logger` from `ctx` or `Default()`
- `NameSpace(label string) Log`
- `With(args ...any) Log` / `WithGroup(name string) Log`
- `SetLevel(level LogLevel)` / `GetLevel() LogLevel` / `SetNamespaceLevel(namespace string, level LogLevel)`
- `AddNamespaceHandler(namespace string, h slog.Handler)`
- `SetOutput(level LogLevel, w io.Writer)`
- `Writer(level LogLevel) io.Writer` / `PWriter(label string, level LogLevel) io.Writer`
- `Debug/Info/Warn/Error(ctx, args...)`, `Fatal(ctx, code, args...)`
- `Debugf/Infof/Warnf/Errorf(ctx, format, args...)`, `Fatalf(ctx, code, format, args...)`, `Logf(ctx, level, format, args...)`

### Constructors & Options (`logger.go`, `slog_handler.go`)

- `New(handler slog.Handler, opts ...Option) *Logger`
- `WithLevel(level LogLevel) Option`
- `WithPrefix(prefix string) Option`
- `WithNamespaceLevel(namespace string, level LogLevel) Option`
- `WithNamespaceHandler(namespace string, h slog.Handler) Option`
- `NewConsoleHandler(opts ConsoleOptions) *ConsoleHandler`
- `WrapHandler(h slog.Handler) slog.Handler`
- `RegisterContextExtractor(fn ContextExtractor)`

### `Log` Interface (`logger.go`)

- `Writer(level LogLevel) io.Writer`
- `PWriter(label string, level LogLevel) io.Writer`
- `NameSpace(label string) Log`
- `With(args ...any) Log`
- `WithGroup(name string) Log`
- `WithContext(ctx context.Context) Log`
- `Slog() *slog.Logger`
- `GetLevel() LogLevel` / `SetLevel(level LogLevel)` / `SetNamespaceLevel(namespace string, level LogLevel)`
- `AddNamespaceHandler(namespace string, h slog.Handler)`
- `SetOutput(level LogLevel, w io.Writer)`
- `Debug/Info/Warn/Error/Log`, `Debugf/Infof/Warnf/Errorf/Logf`, `Fatal/Fatalf` (all `ctx`-first)
- `WriteString(s string) (int, error)`
