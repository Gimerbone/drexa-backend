package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLegacyAPIPrefix(t *testing.T) {
	var seen string
	h := LegacyAPIPrefix("/healthz", "/readyz")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.URL.Path
	}))

	cases := map[string]string{
		"/auth/login":        "/api/v1/auth/login",
		"/market/ws":         "/api/v1/market/ws",
		"/api/v1/auth/login": "/api/v1/auth/login",
		"/api/v1":            "/api/v1",
		"/healthz":           "/healthz",
		"/readyz":            "/readyz",
		"/payments/webhook":  "/api/v1/payments/webhook",
		"/":                  "/api/v1/",
	}
	for in, want := range cases {
		seen = ""
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, in, nil))
		if seen != want {
			t.Errorf("%s → %s, want %s", in, seen, want)
		}
	}
}
