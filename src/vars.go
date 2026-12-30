package django

import (
	"fmt"
)

const (

	// Run the application in debug mode
	APPVAR_DEBUG = "DEBUG" // bool

	// Allowed hosts for the application, e.g. ["*"] - if the host is not in this list, the application will return an error when serving.
	APPVAR_ALLOWED_HOSTS = "ALLOWED_HOSTS" // []string (e.g. ["*"])

	// Use recoverer middleware for the application to recover from panics
	APPVAR_RECOVERER = "RECOVERER" // bool (use recoverer middleware)

	// Host address to bind the application's server to, e.g. "localhost"
	APPVAR_HOST = "HOST" // string

	// Port to bind the application's server to, e.g. "8080"
	APPVAR_PORT = "PORT" // string

	// The URL to serve static files from, e.g. "/static/"
	APPVAR_STATIC_URL = "STATIC_URL" // string

	// The URL to serve media files from, e.g. "/media/"
	APPVAR_MEDIA_URL = "MEDIA_URL" // string

	// The backend to serve media files from, e.g. "/media/"
	APPVAR_MEDIA_BACKEND = "MEDIA_BACKEND" // string

	// The maximum memory to pass to request.ParseMultiPartForm
	APPVAR_MAX_FORM_MEMORY = "APPVAR_MAX_FORM_MEMORY" // int

	// The port to bind the application's server to for TLS, e.g. "443"
	APPVAR_TLS_PORT = "TLS_PORT" // string

	// The path to the certificate file for TLS
	APPVAR_TLS_CERT = "TLS_CERT" // /path/to/cert.pem

	// The path to the key file for TLS
	APPVAR_TLS_KEY = "TLS_KEY" // /path/to/key.pem

	// A custom TLS configuration for the application
	APPVAR_TLS_CONFIG = "TLS_CONFIG" // *tls.Config

	// The database connection for the application
	APPVAR_DATABASE = "DATABASE" // drivers.Database

	// Continue running the application after executing cli- commands
	APPVAR_CONTINUE_AFTER_COMMANDS = "CONTINUE_AFTER_COMMAND" // bool

	// Log all routes that are accessed
	APPVAR_ROUTE_LOGGING_ENABLED = "ROUTE_LOGGING_ENABLED" // bool

	// Log static routes that are accessed
	APPVAR_STATIC_ROUTE_LOGGING_ENABLED = "STATIC_ROUTE_LOGGING_ENABLED" // bool

	// Set the maxage on the cache for static
	// If 0, no caching headers will be sent.
	APPVAR_STATIC_ROUTE_CACHING_MAXAGE = "STATIC_ROUTE_CACHING_MAXAGE" // int

	// Wether the webserver is behind a proxy
	// This is so the application knows to use different headers to, for example
	// get the remote address of the client
	APPVAR_REQUESTS_PROXIED = "REQUESTS_PROXIED" // bool

	// The session manager for the application
	APPVAR_SESSION_MANAGER = "SESSION_MANAGER" // *scs.SessionManager

	// Disable nosurf middleware for the application
	APPVAR_DISABLE_NOSURF = "DISABLE_NOSURF" // bool

	// Minimum log level for the application logger
	APPVAR_LOG_LEVEL = "LOG_LEVEL" // logger.LogLevel

	// Prefix/namespace for the application logger
	APPVAR_LOG_PREFIX = "LOG_PREFIX" // string

	// Output writer for the default console logger
	APPVAR_LOG_OUTPUT = "LOG_OUTPUT" // io.Writer

	// Optional slog.Handler overriding the default console handler
	APPVAR_LOG_HANDLER = "LOG_HANDLER" // slog.Handler

	// Per-namespace minimum log level overrides
	APPVAR_LOG_NAMESPACE_LEVELS = "LOG_NAMESPACE_LEVELS" // map[string]logger.LogLevel

	// Per-namespace additional slog.Handler outputs fanned out alongside the root handler
	APPVAR_LOG_NAMESPACE_HANDLERS = "LOG_NAMESPACE_HANDLERS" // map[string]slog.Handler

	// Duration threshold above which SQL queries log at WARN level (0 disables slow-query warnings)
	APPVAR_LOG_SQL_SLOW_THRESHOLD = "LOG_SQL_SLOW_THRESHOLD" // time.Duration
)

const DEFAULT_MAX_FORM_MEMORY int = 1024 * 1024 * 64

func APPVAR_ErrorCode(code int) string {
	return fmt.Sprintf("HandleErrorCode%d", code)
}
