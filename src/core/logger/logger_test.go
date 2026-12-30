package logger_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/src/core/logger"
)

type LoggerTestStruct struct {
	b           bytes.Buffer
	LoggerLevel logger.LogLevel
	Level       logger.LogLevel
	Expected    string
	Input       string
}

var (
	outputBuffer    = new(bytes.Buffer)
	LoggerTestCases = []LoggerTestStruct{
		{LoggerLevel: logger.DBG, Level: logger.DBG, Expected: "[DEBUG]: test", Input: "test"},
		{LoggerLevel: logger.DBG, Level: logger.INF, Expected: "[INFO]: test", Input: "test"},
		{LoggerLevel: logger.DBG, Level: logger.WRN, Expected: "[WARN]: test", Input: "test"},
		{LoggerLevel: logger.DBG, Level: logger.ERR, Expected: "[ERROR]: test", Input: "test"},
		{LoggerLevel: logger.ERR, Level: logger.DBG, Expected: "", Input: "test"},
		{LoggerLevel: logger.ERR, Level: logger.INF, Expected: "", Input: "test"},
		{LoggerLevel: logger.ERR, Level: logger.WRN, Expected: "", Input: "test"},
		{LoggerLevel: logger.ERR, Level: logger.ERR, Expected: "[ERROR]: test", Input: "test"},
	}
)

func init() {
	logger.Setup(&logger.Logger{
		Level:       logger.WRN,
		OutputDebug: outputBuffer,
		OutputInfo:  outputBuffer,
		OutputWarn:  outputBuffer,
		OutputError: outputBuffer,
	})
}

func Difference(a, b string) (string, string, string) {
	var diff string
	var i int
	for i = 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			diff += "^"
		} else {
			diff += " "
		}
	}
	for ; i < len(a); i++ {
		diff += "^"
		diff += " character (a): " + fmt.Sprint(rune(a[i]))
	}
	for ; i < len(b); i++ {
		diff += "^"
		diff += " character (b): " + fmt.Sprint(rune(b[i]))
	}
	return diff, a, b
}

func TestLogWriter(t *testing.T) {
	for _, test := range LoggerTestCases {
		var log = &logger.Logger{
			Level:       test.LoggerLevel,
			OutputDebug: &test.b,
			OutputInfo:  &test.b,
			OutputWarn:  &test.b,
			OutputError: &test.b,
		}
		var lw = log.Writer(test.Level)
		test.b.Reset()

		lw.Write([]byte(test.Input))

		if test.b.String() != test.Expected {
			t.Errorf("LogWriter.Write failed: %s != %s", test.b.String(), test.Expected)
		}
	}
}

func TestLogger(t *testing.T) {
	for _, test := range LoggerTestCases {
		var log = &logger.Logger{
			Level:       test.LoggerLevel,
			OutputDebug: &test.b,
			OutputInfo:  &test.b,
			OutputWarn:  &test.b,
			OutputError: &test.b,
		}
		test.b.Reset()

		switch test.Level {
		case logger.DBG:
			log.Debug(t.Context(), test.Input)
		case logger.INF:
			log.Info(t.Context(), test.Input)
		case logger.WRN:
			log.Warn(t.Context(), test.Input)
		case logger.ERR:
			log.Error(t.Context(), test.Input)
		}

		var expected = test.Expected
		if expected != "" {
			expected = fmt.Sprintf("%s\n", test.Expected)
		}
		if test.b.String() != expected {
			var diff, a, b string = Difference(
				test.b.String(), expected,
			)
			t.Errorf("Logger failed (%s <= %s): %s != %s\n%s\n%s\n%s", test.LoggerLevel, test.Level, test.b.String(), expected, a, b, diff)
		}
	}
}

func TestDebugfAndDynamicNamespaceLevels(t *testing.T) {
	var buf bytes.Buffer
	root := &logger.Logger{
		Level:       logger.DBG,
		Prefix:      "django",
		OutputDebug: &buf,
		OutputInfo:  &buf,
		OutputWarn:  &buf,
		OutputError: &buf,
	}
	sqlLog := root.NameSpace("SQL")

	// Raising parent level dynamically must suppress Debugf on both root and existing children.
	root.SetLevel(logger.INF)
	root.Debugf(t.Context(), "hidden root %d", 1)
	sqlLog.Debugf(t.Context(), "hidden sql %d", 2)
	if buf.Len() != 0 {
		t.Fatalf("expected Debugf suppressed at INF level, got %q", buf.String())
	}

	// Per-namespace level override enables Debugf on SQL only.
	root.SetNamespaceLevel("SQL", logger.DBG)
	root.Debugf(t.Context(), "still hidden")
	sqlLog.Debugf(t.Context(), "visible sql %d", 3)
	if got := buf.String(); got != "[DEBUG / django / SQL]: visible sql 3\n" {
		t.Fatalf("unexpected namespace override output: %q", got)
	}

	// Sub-namespaces inherit parent namespace level overrides, and more specific overrides win.
	buf.Reset()
	shopPay := root.NameSpace("shop").NameSpace("payments")
	root.SetNamespaceLevel("shop", logger.DBG)
	shopPay.Debugf(t.Context(), "inherited from shop")
	if got := buf.String(); got != "[DEBUG / django / shop / payments]: inherited from shop\n" {
		t.Fatalf("expected sub-namespace to inherit parent override, got %q", got)
	}
	buf.Reset()
	root.SetNamespaceLevel("shop / payments", logger.ERR)
	shopPay.Warnf(t.Context(), "suppressed by specific override")
	if buf.Len() != 0 {
		t.Fatalf("expected specific sub-namespace override to suppress warn, got %q", buf.String())
	}
}

func TestWrapPrefixCalledOnce(t *testing.T) {
	var buf bytes.Buffer
	calls := 0
	log := &logger.Logger{
		Level:       logger.INF,
		OutputDebug: &buf,
		OutputInfo:  &buf,
		OutputWarn:  &buf,
		OutputError: &buf,
		WrapPrefix: func(_ context.Context, _ logger.LogLevel, s string) string {
			calls++
			return "<" + s + ">"
		},
	}
	log.Infof(t.Context(), "hello")
	if calls != 1 {
		t.Fatalf("WrapPrefix called %d times, want 1", calls)
	}
	if got := buf.String(); got != "<[INFO]: >hello\n" {
		t.Fatalf("unexpected output: %q", got)
	}
}

func TestStructuredAttrsSafetyRedactionAndContextExtractor(t *testing.T) {
	type reqIDKey struct{}
	logger.RegisterContextExtractor(func(ctx context.Context) []slog.Attr {
		if id, ok := ctx.Value(reqIDKey{}).(string); ok && id != "" {
			return []slog.Attr{slog.String("request_id", id)}
		}
		return nil
	})

	var buf bytes.Buffer
	log := logger.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}),
		logger.WithLevel(logger.DBG),
		logger.WithPrefix("shop"),
	)

	ctx := context.WithValue(context.Background(), reqIDKey{}, "req-42")
	ctx = logger.IntoContext(ctx, log.NameSpace("paynl"))

	logger.Ctx(ctx).
		With("order_id", "ORD-1", "api_token", "super-secret-token", slog.Group("auth", slog.String("password", "hunter2"), slog.String("user", "alice"))).
		Infof(ctx, "checkout started")

	var entry map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &entry); err != nil {
		t.Fatalf("unmarshal JSON log failed: %v (%s)", err, buf.String())
	}
	if entry["msg"] != "checkout started" {
		t.Fatalf("msg = %v, want checkout started", entry["msg"])
	}
	if entry["namespace"] != "shop / paynl" {
		t.Fatalf("namespace = %v, want shop / paynl", entry["namespace"])
	}
	if entry["request_id"] != "req-42" {
		t.Fatalf("request_id = %v, want req-42", entry["request_id"])
	}
	if entry["order_id"] != "ORD-1" {
		t.Fatalf("order_id = %v, want ORD-1", entry["order_id"])
	}
	if entry["api_token"] != "REDACTED" {
		t.Fatalf("api_token was not redacted: %v", entry["api_token"])
	}
	authMap, _ := entry["auth"].(map[string]any)
	if authMap["password"] != "REDACTED" || authMap["user"] != "alice" {
		t.Fatalf("nested group redaction failed: %+v", authMap)
	}
	if strings.Contains(buf.String(), "super-secret-token") || strings.Contains(buf.String(), "hunter2") {
		t.Fatalf("secret leaked in JSON output: %s", buf.String())
	}
}

func TestSlogInteropAndConsoleAttrs(t *testing.T) {
	var buf bytes.Buffer
	log := &logger.Logger{
		Level:       logger.INF,
		Prefix:      "app",
		OutputDebug: &buf,
		OutputInfo:  &buf,
		OutputWarn:  &buf,
		OutputError: &buf,
	}

	sl := log.NameSpace("epay").Slog()
	sl.Info("purchase complete", "tx_id", "TX-9", "pin", "9999-8888")

	got := buf.String()
	if !strings.Contains(got, "[INFO / app / epay]: purchase complete") {
		t.Fatalf("unexpected console slog prefix: %q", got)
	}
	if !strings.Contains(got, "tx_id=TX-9") || !strings.Contains(got, "pin=REDACTED") || strings.Contains(got, "9999-8888") {
		t.Fatalf("unexpected console slog attrs: %q", got)
	}
}

func TestNamespaceHandlerFanOut(t *testing.T) {
	var consoleBuf, shopBuf, payBuf bytes.Buffer
	root := &logger.Logger{
		Level:       logger.INF,
		Prefix:      "django",
		OutputDebug: &consoleBuf,
		OutputInfo:  &consoleBuf,
		OutputWarn:  &consoleBuf,
		OutputError: &consoleBuf,
	}
	root.AddNamespaceHandler("shop", slog.NewJSONHandler(&shopBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	root.AddNamespaceHandler("shop / payments", slog.NewJSONHandler(&payBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	ctx := t.Context()

	// Unrelated namespace goes to console only.
	root.NameSpace("auth").Infof(ctx, "user signed in")
	if shopBuf.Len() != 0 || payBuf.Len() != 0 {
		t.Fatalf("auth log leaked to shop/payments handlers: shop=%q pay=%q", shopBuf.String(), payBuf.String())
	}

	// "shop" goes to console + shop JSON (with secret redaction), not payments.
	root.NameSpace("shop").
		With("cart_id", "C-1", "api_token", "secret-shop-key").
		Infof(ctx, "cart updated")
	if payBuf.Len() != 0 {
		t.Fatalf("shop log leaked to payments handler: %q", payBuf.String())
	}

	// "shop / payments" goes to console + shop JSON + payments JSON (once each).
	root.NameSpace("shop").
		NameSpace("payments").
		With("order_id", "ORD-7", "secret", "s3cr3t").
		Warnf(ctx, "payment retry")

	if !strings.Contains(consoleBuf.String(), "[INFO / django / auth]: user signed in") ||
		!strings.Contains(consoleBuf.String(), "[INFO / django / shop]: cart updated") ||
		!strings.Contains(consoleBuf.String(), "[WARN / django / shop / payments]: payment retry") {
		t.Fatalf("console buffer missing expected lines: %q", consoleBuf.String())
	}

	shopLines := strings.Split(strings.TrimSpace(shopBuf.String()), "\n")
	if len(shopLines) != 2 {
		t.Fatalf("expected 2 shop JSON lines, got %d: %q", len(shopLines), shopBuf.String())
	}
	var shopEntry map[string]any
	if err := json.Unmarshal([]byte(shopLines[0]), &shopEntry); err != nil {
		t.Fatalf("invalid shop JSON: %v", err)
	}
	if shopEntry["namespace"] != "django / shop" || shopEntry["cart_id"] != "C-1" || shopEntry["api_token"] != "REDACTED" {
		t.Fatalf("unexpected shop entry: %+v", shopEntry)
	}

	payLines := strings.Split(strings.TrimSpace(payBuf.String()), "\n")
	if len(payLines) != 1 {
		t.Fatalf("expected 1 payments JSON line, got %d: %q", len(payLines), payBuf.String())
	}
	var payEntry map[string]any
	if err := json.Unmarshal([]byte(payLines[0]), &payEntry); err != nil {
		t.Fatalf("invalid payments JSON: %v", err)
	}
	if payEntry["namespace"] != "django / shop / payments" || payEntry["order_id"] != "ORD-7" || payEntry["secret"] != "REDACTED" {
		t.Fatalf("unexpected payments entry: %+v", payEntry)
	}
	if strings.Contains(shopBuf.String(), "secret-shop-key") || strings.Contains(payBuf.String(), "s3cr3t") {
		t.Fatalf("secret leaked into namespace handler output")
	}

	// Custom root handler at WARN + namespace level DBG + namespace handler at DEBUG.
	var rootJSONBuf, dbgShopBuf bytes.Buffer
	custom := logger.New(
		slog.NewJSONHandler(&rootJSONBuf, &slog.HandlerOptions{Level: slog.LevelWarn}),
		logger.WithLevel(logger.WRN),
		logger.WithNamespaceLevel("shop", logger.DBG),
		logger.WithNamespaceHandler("shop", slog.NewJSONHandler(&dbgShopBuf, &slog.HandlerOptions{Level: slog.LevelDebug})),
	)
	custom.NameSpace("shop").Debugf(ctx, "verbose shop detail")
	if rootJSONBuf.Len() != 0 {
		t.Fatalf("expected root WARN handler to skip debug log, got %q", rootJSONBuf.String())
	}
	if !strings.Contains(dbgShopBuf.String(), "verbose shop detail") {
		t.Fatalf("expected namespace DEBUG handler to receive debug log, got %q", dbgShopBuf.String())
	}
}

func TestContextWithAttrs(t *testing.T) {
	var jsonBuf, consoleBuf bytes.Buffer
	jsonLog := logger.New(
		slog.NewJSONHandler(&jsonBuf, &slog.HandlerOptions{Level: slog.LevelDebug}),
		logger.WithLevel(logger.DBG),
		logger.WithPrefix("app"),
	)
	consoleLog := &logger.Logger{
		Level:       logger.INF,
		Prefix:      "app",
		OutputDebug: &consoleBuf,
		OutputInfo:  &consoleBuf,
		OutputWarn:  &consoleBuf,
		OutputError: &consoleBuf,
	}

	parentCtx := logger.ContextWithAttrs(t.Context(), "request_id", "req-7")
	childCtx := logger.ContextWithAttrs(parentCtx, "table", "orders", "api_token", "secret-val")

	// Parent must not be mutated by child ContextWithAttrs.
	if len(logger.ContextAttrs(parentCtx)) != 1 {
		t.Fatalf("parent ctx attrs mutated: %+v", logger.ContextAttrs(parentCtx))
	}

	// Namespaced JSON log receives context attrs without changing namespace.
	jsonLog.NameSpace("SQL").Infof(childCtx, "SELECT 1")
	var entry map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(jsonBuf.Bytes()), &entry); err != nil {
		t.Fatalf("invalid JSON: %v (%s)", err, jsonBuf.String())
	}
	if entry["namespace"] != "app / SQL" || entry["request_id"] != "req-7" || entry["table"] != "orders" || entry["api_token"] != "REDACTED" {
		t.Fatalf("unexpected JSON entry with context attrs: %+v", entry)
	}
	if strings.Contains(jsonBuf.String(), "secret-val") {
		t.Fatalf("secret leaked in JSON output: %s", jsonBuf.String())
	}

	// Namespaced console log receives redacted context attrs too.
	consoleLog.NameSpace("SQL").Infof(childCtx, "SELECT 1")
	got := consoleBuf.String()
	if !strings.Contains(got, "[INFO / app / SQL]: SELECT 1") ||
		!strings.Contains(got, "request_id=req-7") ||
		!strings.Contains(got, "table=orders") ||
		!strings.Contains(got, "api_token=REDACTED") ||
		strings.Contains(got, "secret-val") {
		t.Fatalf("unexpected console output with context attrs: %q", got)
	}
}
