package httputils

import "testing"

func TestIsSafeRedirectURL(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{name: "root", raw: "/", want: true},
		{name: "simple local path", raw: "/admin/users/", want: true},
		{name: "local path with query and fragment", raw: "/admin/login/?next=/home#top", want: true},
		{name: "local path with external query value", raw: "/redirect?url=https://example.com", want: true},
		{name: "empty", raw: "", want: false},
		{name: "relative without leading slash", raw: "admin/users", want: false},
		{name: "protocol relative", raw: "//evil.com/path", want: false},
		{name: "absolute http", raw: "http://evil.com/path", want: false},
		{name: "absolute https", raw: "https://evil.com/path", want: false},
		{name: "javascript scheme", raw: "javascript:alert(1)", want: false},
		{name: "slash backslash", raw: `/\evil.com`, want: false},
		{name: "embedded backslash", raw: `/admin\evil`, want: false},
		{name: "encoded double slash", raw: "/%2f/evil.com", want: false},
		{name: "control char crlf", raw: "/admin\r\nSet-Cookie: a=b", want: false},
		{name: "control char tab", raw: "/admin\tpath", want: false},
		{name: "control char del", raw: "/admin\x7fpath", want: false},
		{name: "invalid percent encoding", raw: "/admin/%zz", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsSafeRedirectURL(tc.raw); got != tc.want {
				t.Errorf("IsSafeRedirectURL(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestSanitizeRedirectURL(t *testing.T) {
	if got := SanitizeRedirectURL("/admin/home"); got != "/admin/home" {
		t.Errorf("SanitizeRedirectURL safe without fallback = %q, want %q", got, "/admin/home")
	}
	if got := SanitizeRedirectURL("/admin/home", "/fallback"); got != "/admin/home" {
		t.Errorf("SanitizeRedirectURL safe with fallback = %q, want %q", got, "/admin/home")
	}
	if got := SanitizeRedirectURL("https://evil.com"); got != "" {
		t.Errorf("SanitizeRedirectURL unsafe without fallback = %q, want %q", got, "")
	}
	if got := SanitizeRedirectURL("https://evil.com", "/fallback"); got != "/fallback" {
		t.Errorf("SanitizeRedirectURL unsafe with fallback = %q, want %q", got, "/fallback")
	}
	if got := SanitizeRedirectURL("//evil.com", "", "/second"); got != "/second" {
		t.Errorf("SanitizeRedirectURL unsafe with empty then non-empty fallback = %q, want %q", got, "/second")
	}
}
