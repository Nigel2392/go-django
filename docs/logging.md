# Logging

Logging in Go-Django is handled by the `logger` package (`github.com/Nigel2392/go-django/src/core/logger`), a `log/slog`-backed, context-first logger built on a static namespace tree with dynamic per-node levels, per-namespace `slog.Handler` fan-out, structured attributes & groups, request-scoped context propagation, global context extractors, automatic secret redaction via `src/core/secrets/safety`, and structured SQL query logging.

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

---

## Log Levels

Available log levels (`logger.LogLevel`):

| Constant | Value | `slog.Level` | `String()` |
| --- | --- | --- | --- |
| `logger.DBG` | `0` | `slog.LevelDebug` (`-4`) | `"DEBUG"` |
| `logger.INF` | `1` | `slog.LevelInfo` (`0`) | `"INFO"` (default) |
| `logger.WRN` | `2` | `slog.LevelWarn` (`4`) | `"WARN"` |
| `logger.ERR` | `3` | `slog.LevelError` (`8`) | `"ERROR"` |
| `logger.CRIT` | `100` | `slog.LevelError+4` (`12`) | `"CRITICAL"` (`Fatal` / `Fatalf`, calls `os.Exit(code)`) |
| `logger.OutputAll` | `-1` | *(used with `SetOutput`)* | — |

`LogLevel` implements `slog.Leveler`, `driver.Valuer`, and `sql.Scanner`. Parse a level name case-insensitively with `logger.ParseLogLevel(s string) (LogLevel, error)`.

---

## The `Log` Interface

Every logging method takes `context.Context` as its first parameter (a `nil` context safely falls back to the logger's bound `Context` or `context.Background()`):

```go
type Log interface {
    // Getters & derivation
    Writer(level LogLevel) io.Writer
    PWriter(label string, level LogLevel) io.Writer
    NameSpace(label string) Log
    With(args ...any) Log
    WithGroup(name string) Log
    WithContext(ctx context.Context) Log
    Slog() *slog.Logger
    GetLevel() LogLevel

    // Setters
    SetOutput(level LogLevel, w io.Writer)
    SetLevel(level LogLevel)
    SetNamespaceLevel(namespace string, level LogLevel)
    AddNamespaceHandler(namespace string, h slog.Handler)

    // Logging
    Debug(ctx context.Context, args ...interface{})
    Info(ctx context.Context, args ...interface{})
    Warn(ctx context.Context, args ...interface{})
    Error(ctx context.Context, args ...interface{})
    Fatal(ctx context.Context, errorcode int, args ...interface{})
    Debugf(ctx context.Context, format string, args ...interface{})
    Infof(ctx context.Context, format string, args ...interface{})
    Warnf(ctx context.Context, format string, args ...interface{})
    Errorf(ctx context.Context, format string, args ...interface{})
    Fatalf(ctx context.Context, errorcode int, format string, args ...interface{})
    Log(ctx context.Context, level LogLevel, args ...interface{})
    Logf(ctx context.Context, level LogLevel, format string, args ...interface{})
    WriteString(s string) (n int, err error)
}
```

---

## Configuring Logging

### Via `django.Configure(...)` Root Settings (Recommended)

When `django.AppLogger(...)` is not passed, `app.Initialize()` builds and installs the global logger from root settings:

```go
shopLogFile, _ := os.OpenFile("shop.jsonl", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)

app := django.App(
    django.Configure(map[string]any{
        django.APPVAR_ALLOWED_HOSTS: []string{"*"},
        django.APPVAR_LOG_LEVEL:     logger.INF,
        django.APPVAR_LOG_PREFIX:    "myapp",
        django.APPVAR_LOG_OUTPUT:    os.Stdout, // default console writer (ignored if APPVAR_LOG_HANDLER is set)
        // Optional: replace the root console output globally with any slog.Handler:
        // django.APPVAR_LOG_HANDLER: slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}),
        django.APPVAR_LOG_NAMESPACE_LEVELS: map[string]logger.LogLevel{
            "SQL":             logger.WRN,
            "trans":           logger.WRN,
            "shop":            logger.DBG,
            "shop / payments": logger.INF,
        },
        // Fan-out specific namespaces (and their descendants) to extra slog.Handlers
        // alongside the root console/custom output:
        django.APPVAR_LOG_NAMESPACE_HANDLERS: map[string]slog.Handler{
            "shop": slog.NewJSONHandler(shopLogFile, &slog.HandlerOptions{Level: slog.LevelDebug}),
        },
        // Log SQL queries taking >= 200ms at WARN level:
        django.APPVAR_LOG_SQL_SLOW_THRESHOLD: 200 * time.Millisecond,
    }),
)
```

### Via `django.AppLogger(...)` or `logger.SetupSlog(...)`

```go
// Replace global logger with a JSON slog.Handler:
logger.SetupSlog(
    slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}),
    logger.WithLevel(logger.INF),
    logger.WithPrefix("myapp"),
    logger.WithNamespaceLevel("SQL", logger.WRN),
    logger.WithNamespaceHandler("shop", slog.NewJSONHandler(shopLogFile, nil)),
)

// Or pass directly to django.App:
app := django.App(
    django.AppLogger(logger.New(
        slog.NewJSONHandler(os.Stdout, nil),
        logger.WithLevel(logger.INF),
        logger.WithPrefix("myapp"),
    )),
)
```

`logger.Setup(l)` and `logger.SetupSlog(...)` automatically call `slog.SetDefault(l.Slog())` so standard library and third-party `slog.InfoContext(ctx, ...)` calls flow through Go-Django's logger.

### Per-Level Console Outputs

When using the default console writer (`Handler == nil`), `nil` outputs chain upward (`OutputDebug` → `io.Discard`, `OutputInfo` → `OutputDebug`, `OutputWarn` → `OutputInfo`, `OutputError` → `OutputWarn`). Update live outputs at runtime with `SetOutput`:

```go
logger.SetOutput(logger.OutputAll, os.Stdout)
logger.SetOutput(logger.ERR, os.Stderr)
```

---

## Using the Global Logger &amp; Structured Attributes

Package `logger` exports `ctx`-first functions (`Debug`, `Debugf`, `Info`, `Infof`, `Warn`, `Warnf`, `Error`, `Errorf`, `Fatal`, `Fatalf`, `Logf`, `NameSpace`, `With`, `WithGroup`, `IntoContext`, `FromContext`, `Ctx`, `Slog`, `SetOutput`, `SetLevel`, `GetLevel`, `SetNamespaceLevel`, `AddNamespaceHandler`, `Writer`, `PWriter`).

> [!NOTE]
> There is no package-level `logger.Log(...)` function because `Log` is the interface name. Use `logger.Logf(ctx, level, format, args...)`, level-specific helpers (`logger.Info`, `logger.Errorf`, etc.), or call `.Log(ctx, level, args...)` on a `logger.Log` instance.

```go
logger.Info(ctx, "Application started")
logger.Infof(ctx, "Listening on port %d", 8080)

logger.Ctx(ctx).
    NameSpace("shop").
    NameSpace("payments").
    With("order_id", orderID, "provider", "paynl").
    Warn(ctx, "payment verification delayed")

// Nested attribute groups:
logger.Ctx(ctx).
    WithGroup("http").
    With("status", 200, "duration", dur).
    Info(ctx, "request finished")
```

---

## Static Namespace Tree &amp; Per-Namespace Fan-Out

`*Logger` nodes form a statically built tree over the lifetime of the process:

- `logger.NameSpace("shop")` looks up or lazily creates the `"shop"` child node and returns that cached `*Logger` instance (zero allocations on subsequent calls).
- Nested calls (`logger.NameSpace("shop").NameSpace("payments")`) and combined paths (`logger.NameSpace("shop / payments")`) resolve to the **exact same tree node**.
- `SetNamespaceLevel("shop", logger.DBG)` sets the level on the `"shop"` node; all descendants inherit it unless overridden on a deeper node (e.g., `SetNamespaceLevel("shop / payments", logger.INF)`).
- `AddNamespaceHandler("shop", h)` attaches an extra `slog.Handler` to the `"shop"` node; logs emitted under `"shop"` or any descendant (`"shop / payments"`, `"shop / checkout"`, ...) fan out to `h` alongside the root handler.

```go
// Keep regular console output globally, while also writing "shop" (and all sub-namespaces) to JSON:
logger.AddNamespaceHandler(
    "shop",
    slog.NewJSONHandler(shopLogFile, &slog.HandlerOptions{Level: slog.LevelDebug}),
)
```

---

## Context Propagation, Extractors &amp; Secret Redaction

### Request-Scoped Loggers (`IntoContext` / `FromContext` / `Ctx`)

`IntoContext(ctx, l)` returns a `*scopedLogger` that implements **both** `context.Context` and `logger.Log`, so `FromContext(ctx)` / `Ctx(ctx)` hits an O(1) type assertion without a second allocation:

```go
reqLog := logger.NameSpace("http").
    With("request_id", reqID, "ip", django.GetIP(r))
r = r.WithContext(logger.IntoContext(r.Context(), reqLog))

// Downstream anywhere with r.Context():
logger.Infof(r.Context(), "processing checkout")
```

### Ambient Context Attributes (`ContextWithAttrs` / `ContextAttrs`)

Attach pre-redacted attributes to `ctx` without changing the logger's namespace — every downstream log call passing `ctx` (including `logger.NameSpace("SQL")`, `logger.Info`, `logger.Ctx(ctx)`, and `slog.InfoContext`) automatically includes them:

```go
ctx = logger.ContextWithAttrs(ctx, "request_id", reqID, "table", "orders")
logger.NameSpace("SQL").Debugf(ctx, "SELECT * FROM orders")
```

### Global Context Extractors (`RegisterContextExtractor`)

Attach attributes from `ctx` automatically to every log record across console, JSON, and `*slog.Logger` calls:

```go
logger.RegisterContextExtractor(func(ctx context.Context) []slog.Attr {
    if tag := trans.LocaleFromContext(ctx); tag != trans.Und {
        return []slog.Attr{slog.String("locale", tag.String())}
    }
    return nil
})
```

### Automatic Secret Redaction (`src/core/secrets/safety`)

All structured attributes (including nested `slog.Group`s and context-extracted attrs) are checked against `safety.IsSecretField(ctx, key)`. Matching keys (`password`, `api_token`, `secret`, `pin`, `token`, `session_id`, `csrf_token`, etc.) are automatically replaced with `"REDACTED"`. Extend detection with `safety.RegisterChecker(...)`.

---

## `*slog.Logger` Interop

Pass a namespaced `*slog.Logger` directly to third-party packages:

```go
client := sdk.New(sdk.WithLogger(logger.NameSpace("epay").Slog()))

// Or obtain the context-scoped *slog.Logger:
logger.Slog(ctx).InfoContext(ctx, "sync complete", "count", n)
```

---

## SQL Query Logging (`queries/src/drivers`)

Database queries executed through `queries/src/drivers` (`database/sql` and `pgx`) emit structured logs under the `"SQL"` namespace (`drivers.LOG_SQL_NAMESPACE`):

- **Level routing**:
  - Query errors → `ERR` (ignoring benign `sql.ErrTxDone` / `pgx.ErrTxClosed` on `ROLLBACK`)
  - Queries exceeding `drivers.LOG_SQL_SLOW_THRESHOLD` (or `django.APPVAR_LOG_SQL_SLOW_THRESHOLD`) → `WRN`
  - Normal queries → `DBG`
- **Structured attributes**: `driver`, `op` (`QUERY`, `QUERYROW`, `EXEC`, `TRANSACTION_START`, `TRANSACTION_COMMIT`, `TRANSACTION_ROLLBACK`, `PING`, `QUERY|MULTIPLE`), `duration`, `tx` (when in a transaction), `args`, and `err` — plus ORM compiler attributes attached via `logger.ContextWithAttrs` (`action`, `db`, `table`, and when present: `joins`, `limit`, `offset`, `for_update`, `distinct`).
- Control per-context with `drivers.SetLogSQLContext(ctx, false)` / `drivers.LogSQLScope(ctx, false, fn)`, globally via `drivers.LOG_SQL_QUERIES`, or by namespace via `APPVAR_LOG_NAMESPACE_LEVELS["SQL"]` and `APPVAR_LOG_NAMESPACE_HANDLERS["SQL"]`.

---

## `LogWriter` (`Writer` / `PWriter`) &amp; ANSI Color Helpers

### `Writer` and `PWriter`

Bridge APIs expecting an `io.Writer` (e.g. `http.Server.ErrorLog`, `exec.Cmd.Stdout`):

```go
cmd := exec.Command("ls", "-l")
cmd.Stdout = logger.PWriter("ls", logger.INF)
cmd.Stderr = logger.PWriter("ls", logger.ERR)
```

### ANSI Color Helpers (`src/core/logger/wrappers.go`)

- Constants: `CMD_Green`, `CMD_Cyan`, `CMD_Yellow`, `CMD_Red`, `CMD_Bold`, `CMD_Reset`
- `ColoredLogWrapper(ctx, level, prefix)` — default console `WrapPrefix`
- `Colorize(ctx, color, s)` / `FColorize(ctx, w, color, s)`
- `WithSupportsColors(ctx, bool)` / `SupportsColors(ctx)` (defaults to `SUPPORTS_COLORS_DEFAULT = true`)
