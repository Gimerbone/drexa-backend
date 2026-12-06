package usecase

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

const testClientID = "drexa-web.apps.googleusercontent.com"

// fakeTokenInfo answers like Google's tokeninfo endpoint: the body for a known
// token, 400 otherwise.
func fakeTokenInfo(t *testing.T, responses map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		body, ok := responses[r.PostFormValue("access_token")]
		if !ok {
			http.Error(w, `{"error":"invalid_token"}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestVerifyGoogleAccessToken(t *testing.T) {
	srv := fakeTokenInfo(t, map[string]string{
		"ours":        `{"aud":"` + testClientID + `","azp":"` + testClientID + `","email":"a@example.com","email_verified":"true"}`,
		"other-app":   `{"aud":"evil.apps.googleusercontent.com","azp":"evil.apps.googleusercontent.com","email":"a@example.com","email_verified":"true"}`,
		"unverified":  `{"aud":"` + testClientID + `","email":"a@example.com","email_verified":"false"}`,
		"no-email":    `{"aud":"` + testClientID + `"}`,
		"bool-verify": `{"aud":"` + testClientID + `","email":"b@example.com","email_verified":true}`,
	})
	ctx := context.Background()

	tests := []struct {
		name, clientID, token, wantEmail string
		wantErr                          bool
	}{
		{"token issued to our client", testClientID, "ours", "a@example.com", false},
		{"verified flag as JSON bool", testClientID, "bool-verify", "b@example.com", false},
		{"token issued to another client", testClientID, "other-app", "", true},
		{"unverified email", testClientID, "unverified", "", true},
		{"no email scope", testClientID, "no-email", "", true},
		{"invalid token", testClientID, "garbage", "", true},
		{"empty token", testClientID, "", "", true},
		{"client ID not configured", "", "ours", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			email, err := verifyGoogleAccessToken(ctx, srv.URL, tt.clientID, tt.token)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if email != tt.wantEmail {
				t.Fatalf("email = %q, want %q", email, tt.wantEmail)
			}
		})
	}
}
