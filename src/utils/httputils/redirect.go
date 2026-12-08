package httputils

import (
	"net/url"
	"strings"
)

// IsSafeRedirectURL reports whether raw is a safe local relative path to prevent open redirect attacks.
func IsSafeRedirectURL(raw string) bool {
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return false
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '\\' || c < 0x20 || c == 0x7f {
			return false
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return u.Scheme == "" && u.Host == "" && u.Opaque == "" && u.User == nil &&
		strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(u.Path, "//")
}

// SanitizeRedirectURL returns raw when it is a safe local redirect path, or the optional fallback (empty string if omitted), to prevent open redirects.
func SanitizeRedirectURL(raw string, fallback ...string) string {
	if IsSafeRedirectURL(raw) {
		return raw
	}
	for _, f := range fallback {
		if f != "" {
			return f
		}
	}
	return ""
}
