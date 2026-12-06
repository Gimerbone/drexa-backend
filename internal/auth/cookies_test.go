package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The browser must send the refresh token to both /auth/refresh and
// /auth/logout, or logout cannot revoke it.
func TestRefreshCookieReachesRefreshAndLogout(t *testing.T) {
	rec := httptest.NewRecorder()
	setAuthCookies(rec, "access", "refresh")

	var current, legacy *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name != "refresh_token" {
			continue
		}
		if c.MaxAge > 0 {
			current = c
		} else if c.Path == legacyRefreshCookiePath {
			legacy = c
		}
	}
	if current == nil {
		t.Fatal("no refresh_token cookie set")
	}
	for _, route := range []string{"/api/v1/auth/refresh", "/api/v1/auth/logout"} {
		if !strings.HasPrefix(route, current.Path) {
			t.Errorf("refresh cookie path %q is not sent to %s", current.Path, route)
		}
	}
	if strings.HasPrefix("/api/v1/orders", current.Path) {
		t.Errorf("refresh cookie path %q is sent to unrelated routes", current.Path)
	}
	if legacy == nil {
		t.Error("the legacy-path refresh cookie is not expired")
	}
}
