package auth_test

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/PhamNhatQuang207/snapshot/pkg/auth"
	"github.com/PhamNhatQuang207/snapshot/pkg/auth/authtest"
)

const (
	aliceSub = "11111111-1111-4111-8111-111111111111"
	aliceID  = "alice"
)

// echo answers 200 with the Identity the middleware put on the request.
var echo = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	id, ok := auth.FromContext(r.Context())
	if !ok {
		http.Error(w, "no identity", http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"sub": id.Subject, "username": id.Username})
})

func call(t *testing.T, v *auth.Verifier, authorization string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	v.Require(echo).ServeHTTP(rec, req)
	return rec
}

func TestRequire_ValidToken(t *testing.T) {
	iss := authtest.NewIssuer(t)
	v := auth.NewVerifier(iss.Config())

	rec := call(t, v, "Bearer "+iss.Token(t, aliceSub, aliceID))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["sub"] != aliceSub || got["username"] != aliceID {
		t.Fatalf("identity = %v", got)
	}
}

func TestRequire_Rejects(t *testing.T) {
	iss := authtest.NewIssuer(t)
	other := authtest.NewIssuer(t)
	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	valid := func(c map[string]any) {}
	set := func(k string, val any) func(map[string]any) { return func(c map[string]any) { c[k] = val } }
	claims := func(edit func(map[string]any)) map[string]any {
		c := map[string]any{
			"iss": iss.Config().Issuer, "sub": aliceSub, "username": aliceID, "token_use": "access",
			"client_id": authtest.ClientID, "exp": time.Now().Add(time.Hour).Unix(),
		}
		edit(c)
		return c
	}
	b64 := func(v any) string {
		j, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(j)
	}

	cases := map[string]string{
		"no header":                   "",
		"basic scheme":                "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:pw")),
		"empty bearer":                "Bearer ",
		"garbage token":               "Bearer not.a.jwt",
		"expired":                     "Bearer " + iss.Token(t, aliceSub, aliceID, set("exp", time.Now().Add(-2*time.Minute).Unix())),
		"wrong issuer":                "Bearer " + iss.Token(t, aliceSub, aliceID, set("iss", "https://evil.example")),
		"wrong client_id":             "Bearer " + iss.Token(t, aliceSub, aliceID, set("client_id", "other-app")),
		"id token":                    "Bearer " + iss.Token(t, aliceSub, aliceID, set("token_use", "id")),
		"id token with access claims": "Bearer " + iss.Token(t, aliceSub, aliceID, set("aud", "test-client")), // the local mock server's ID token
		"missing token_use":           "Bearer " + iss.Token(t, aliceSub, aliceID, func(c map[string]any) { delete(c, "token_use") }),
		"non-uuid sub":                "Bearer " + iss.Token(t, "alice", aliceID),
		"other key":                   "Bearer " + authtest.Sign(t, otherKey, iss.KeyID(), claims(valid)),
		"unknown kid":                 "Bearer " + other.Token(t, aliceSub, aliceID, set("iss", iss.Config().Issuer)),
		"alg none":                    "Bearer " + b64(map[string]string{"alg": "none", "typ": "JWT"}) + "." + b64(claims(valid)) + ".",
	}
	v := auth.NewVerifier(iss.Config())
	for name, header := range cases {
		t.Run(name, func(t *testing.T) {
			rec := call(t, v, header)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401; body %s", rec.Code, rec.Body)
			}
			if got := rec.Header().Get("WWW-Authenticate"); got != "Bearer" {
				t.Errorf("WWW-Authenticate = %q", got)
			}
			if got := rec.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q", got)
			}
			var body map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] != "unauthorized" || len(body) != 1 {
				t.Errorf("body = %s", rec.Body)
			}
		})
	}
}

func TestRequire_AcceptsLowercaseBearer(t *testing.T) {
	iss := authtest.NewIssuer(t)
	rec := call(t, auth.NewVerifier(iss.Config()), "bearer "+iss.Token(t, aliceSub, aliceID))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestRequire_ClockSkew(t *testing.T) {
	iss := authtest.NewIssuer(t)
	tok := iss.Token(t, aliceSub, aliceID, func(c map[string]any) { c["exp"] = time.Now().Add(-30 * time.Second).Unix() })
	if rec := call(t, auth.NewVerifier(iss.Config()), "Bearer "+tok); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 within the 60 s skew", rec.Code)
	}
}

func TestVerifier_KeysUnavailableThenRecover(t *testing.T) {
	iss := authtest.NewIssuer(t)
	iss.SetDown(true)
	v := auth.NewVerifier(iss.Config()) // must not need the issuer to construct
	tok := "Bearer " + iss.Token(t, aliceSub, aliceID)

	if rec := call(t, v, tok); rec.Code != http.StatusUnauthorized {
		t.Fatalf("keys down: status = %d, want 401", rec.Code)
	}
	iss.SetDown(false)
	if rec := call(t, v, tok); rec.Code != http.StatusOK {
		t.Fatalf("keys back: status = %d, want 200 without a restart", rec.Code)
	}
}

func TestConfigFromEnv(t *testing.T) {
	t.Run("missing issuer", func(t *testing.T) {
		t.Setenv("AUTH_ISSUER", "")
		t.Setenv("AUTH_CLIENT_ID", "c")
		if _, err := auth.ConfigFromEnv(); err == nil {
			t.Fatal("want error")
		}
	})
	t.Run("missing client id", func(t *testing.T) {
		t.Setenv("AUTH_ISSUER", "https://issuer.example/pool")
		t.Setenv("AUTH_CLIENT_ID", "")
		if _, err := auth.ConfigFromEnv(); err == nil {
			t.Fatal("want error")
		}
	})
	t.Run("default jwks url", func(t *testing.T) {
		t.Setenv("AUTH_ISSUER", "https://issuer.example/pool")
		t.Setenv("AUTH_CLIENT_ID", "c")
		t.Setenv("AUTH_JWKS_URL", "")
		cfg, err := auth.ConfigFromEnv()
		if err != nil {
			t.Fatal(err)
		}
		want := auth.Config{Issuer: "https://issuer.example/pool", ClientID: "c", JWKSURL: "https://issuer.example/pool/.well-known/jwks.json"}
		if cfg != want {
			t.Fatalf("cfg = %+v", cfg)
		}
	})
	t.Run("explicit jwks url", func(t *testing.T) {
		t.Setenv("AUTH_ISSUER", "http://localhost:8090/default")
		t.Setenv("AUTH_CLIENT_ID", "snapshot-local")
		t.Setenv("AUTH_JWKS_URL", "http://mock-oauth2:8080/default/jwks")
		cfg, err := auth.ConfigFromEnv()
		if err != nil || cfg.JWKSURL != "http://mock-oauth2:8080/default/jwks" {
			t.Fatalf("cfg = %+v, err = %v", cfg, err)
		}
	})
}
