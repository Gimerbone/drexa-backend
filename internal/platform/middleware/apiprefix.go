package middleware

import (
	"net/http"
	"strings"
)

const apiPrefix = "/api/v1"

// LegacyAPIPrefix serves requests that lack the /api/v1 prefix as if they had it
// (e.g. /auth/login → /api/v1/auth/login). It replaces the nginx rewrite the old
// docker-compose deployment used, so frontend builds and webhooks configured
// with the bare host (https://api-drexa.tokodoni.com) keep working behind a
// load balancer that cannot rewrite paths. Paths in skip are left untouched.
func LegacyAPIPrefix(skip ...string) func(http.Handler) http.Handler {
	skipSet := make(map[string]struct{}, len(skip))
	for _, p := range skip {
		skipSet[p] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := r.URL.Path
			if _, ok := skipSet[p]; ok || p == apiPrefix || strings.HasPrefix(p, apiPrefix+"/") {
				next.ServeHTTP(w, r)
				return
			}
			r2 := r.Clone(r.Context())
			r2.URL.Path = apiPrefix + p
			if r.URL.RawPath != "" {
				r2.URL.RawPath = apiPrefix + r.URL.RawPath
			}
			next.ServeHTTP(w, r2)
		})
	}
}
