// Package auth checks OIDC access tokens (Amazon Cognito on AWS, a fake OIDC server locally) and
// tells handlers who is calling. Every service checks tokens itself; there is no "auth off" mode.
package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
)

// clockSkew is how long after `exp` a token is still accepted, to allow for clock drift.
const clockSkew = 60 * time.Second

// Config says which login server to trust and which app the tokens must be issued to.
type Config struct {
	Issuer   string // must equal the token's `iss`
	ClientID string // must equal the token's `client_id` (Cognito access tokens have no `aud`)
	JWKSURL  string // where the public signing keys are; defaults to <Issuer>/.well-known/jwks.json
}

// ConfigFromEnv reads AUTH_ISSUER, AUTH_CLIENT_ID and AUTH_JWKS_URL. The first two are required.
func ConfigFromEnv() (Config, error) {
	cfg := Config{
		Issuer:   strings.TrimSpace(os.Getenv("AUTH_ISSUER")),
		ClientID: strings.TrimSpace(os.Getenv("AUTH_CLIENT_ID")),
		JWKSURL:  strings.TrimSpace(os.Getenv("AUTH_JWKS_URL")),
	}
	if cfg.Issuer == "" {
		return Config{}, errors.New("AUTH_ISSUER is required")
	}
	if cfg.ClientID == "" {
		return Config{}, errors.New("AUTH_CLIENT_ID is required")
	}
	if cfg.JWKSURL == "" {
		cfg.JWKSURL = strings.TrimSuffix(cfg.Issuer, "/") + "/.well-known/jwks.json"
	}
	return cfg, nil
}

// Identity is the caller, as stated by a verified token.
type Identity struct {
	Subject  string // the user's permanent ID (a UUID); also their Snapshot user ID
	Username string
}

// Verifier checks access tokens. It is safe for concurrent use.
type Verifier struct {
	clientID string
	verifier *oidc.IDTokenVerifier
}

// NewVerifier does no network I/O: keys are fetched on first use, and fetched again whenever a
// token names a key it hasn't seen (key rotation). A login server that is down at startup only
// makes requests fail until it is back; the service itself still starts and reports ready.
func NewVerifier(cfg Config) *Verifier {
	ctx := oidc.ClientContext(context.Background(), &http.Client{Timeout: 5 * time.Second})
	keys := oidc.NewRemoteKeySet(ctx, cfg.JWKSURL)
	return &Verifier{
		clientID: cfg.ClientID,
		verifier: oidc.NewVerifier(cfg.Issuer, keys, &oidc.Config{
			SkipClientIDCheck:    true, // access tokens carry client_id, not aud; checked below
			SupportedSigningAlgs: []string{oidc.RS256},
			// go-oidc compares exp with Now(); running the clock behind by clockSkew allows drift.
			Now: func() time.Time { return time.Now().Add(-clockSkew) },
		}),
	}
}

var errInvalidToken = errors.New("invalid token")

// Verify checks raw's signature, issuer and expiry, then that it is an access token for our app
// whose subject is a UUID.
func (v *Verifier) Verify(ctx context.Context, raw string) (Identity, error) {
	tok, err := v.verifier.Verify(ctx, raw)
	if err != nil {
		return Identity{}, err
	}
	var c struct {
		TokenUse string `json:"token_use"`
		ClientID string `json:"client_id"`
		Username string `json:"username"`
	}
	if err := tok.Claims(&c); err != nil {
		return Identity{}, err
	}
	// Only access tokens: token_use says so, and only ID tokens carry an audience (`aud`).
	// The aud check also catches the local mock server, whose ID token copies token_use: access.
	if c.TokenUse != "access" || c.ClientID != v.clientID || len(tok.Audience) > 0 {
		return Identity{}, errInvalidToken
	}
	if id, err := uuid.Parse(tok.Subject); err != nil || id.String() != tok.Subject {
		return Identity{}, errInvalidToken
	}
	return Identity{Subject: tok.Subject, Username: c.Username}, nil
}

type ctxKey struct{}

// FromContext returns the caller that Require put on the request context.
func FromContext(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(ctxKey{}).(Identity)
	return id, ok
}

// Require lets a request through only with a valid `Authorization: Bearer <access token>`.
// Anything else gets 401. The token is never logged.
func (v *Verifier) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, raw, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		raw = strings.TrimSpace(raw)
		if !ok || !strings.EqualFold(scheme, "Bearer") || raw == "" {
			unauthorized(w)
			return
		}
		id, err := v.Verify(r.Context(), raw)
		if err != nil {
			unauthorized(w)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, id)))
	})
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
}
