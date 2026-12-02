// Package authtest is a test-only, in-memory login server: it holds an RSA key, serves the public
// half as JWKS over httptest, and mints access tokens shaped like Cognito's.
package authtest

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PhamNhatQuang207/snapshot/pkg/auth"
	"github.com/go-jose/go-jose/v4"
)

// ClientID is the app client every token from an Issuer is issued to.
const ClientID = "test-client"

// Issuer is a fake login server for tests.
type Issuer struct {
	srv  *httptest.Server
	key  *rsa.PrivateKey
	kid  string
	down atomic.Bool
}

// NewIssuer starts a JWKS server with a fresh key; it is closed when the test ends.
func NewIssuer(t testing.TB) *Issuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	i := &Issuer{key: key, kid: fmt.Sprintf("kid-%d", time.Now().UnixNano())}
	i.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if i.down.Load() || r.URL.Path != "/jwks" {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		set := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: i.kid, Algorithm: "RS256", Use: "sig"}}}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(set)
	}))
	t.Cleanup(i.srv.Close)
	return i
}

// Config points a verifier at this issuer.
func (i *Issuer) Config() auth.Config {
	return auth.Config{Issuer: i.srv.URL, ClientID: ClientID, JWKSURL: i.srv.URL + "/jwks"}
}

// SetDown makes the JWKS endpoint answer 503 (down=true) or work again (down=false).
func (i *Issuer) SetDown(down bool) { i.down.Store(down) }

// Token returns a valid access token for sub/username, unless edit changes its claims
// (set a value to change it, delete a key to drop it).
func (i *Issuer) Token(t testing.TB, sub, username string, edit ...func(claims map[string]any)) string {
	t.Helper()
	now := time.Now()
	claims := map[string]any{
		"iss":       i.srv.URL,
		"sub":       sub,
		"username":  username,
		"token_use": "access",
		"client_id": ClientID,
		"iat":       now.Unix(),
		"exp":       now.Add(time.Hour).Unix(),
	}
	for _, e := range edit {
		e(claims)
	}
	return Sign(t, i.key, i.kid, claims)
}

// Sign signs claims with key (RS256) under key ID kid. Tests use it to forge tokens.
func Sign(t testing.TB, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", kid))
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := signer.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := sig.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// KeyID returns the key ID this issuer signs with.
func (i *Issuer) KeyID() string { return i.kid }
