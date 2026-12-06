package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const googleTokenInfoURL = "https://oauth2.googleapis.com/tokeninfo"

var googleHTTPClient = &http.Client{Timeout: 10 * time.Second}

// verifyGoogleAccessToken asks Google who an access token belongs to and returns
// the account's email. It rejects tokens that were issued to another OAuth client,
// so a token obtained by some other app cannot be used to sign in to Drexa.
func verifyGoogleAccessToken(ctx context.Context, tokenInfoURL, clientID, token string) (string, error) {
	if clientID == "" {
		return "", errors.New("google_login: GOOGLE_CLIENT_ID is not configured")
	}
	if token == "" {
		return "", errors.New("google_login: empty token")
	}

	form := url.Values{"access_token": {token}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenInfoURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("google_login: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := googleHTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("google_login: fetch tokeninfo: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("google_login: invalid token (status %d)", resp.StatusCode)
	}

	var info struct {
		Aud           string          `json:"aud"`
		Azp           string          `json:"azp"`
		Email         string          `json:"email"`
		EmailVerified json.RawMessage `json:"email_verified"` // "true" (string) from tokeninfo
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return "", fmt.Errorf("google_login: decode tokeninfo: %w", err)
	}

	if info.Aud != clientID && info.Azp != clientID {
		return "", errors.New("google_login: token was issued to a different client")
	}
	if info.Email == "" {
		return "", errors.New("google_login: no email found in token")
	}
	if v := strings.Trim(string(info.EmailVerified), `"`); v != "true" {
		return "", errors.New("google_login: email is not verified")
	}
	return info.Email, nil
}
