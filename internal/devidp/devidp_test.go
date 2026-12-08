package devidp_test

import (
	"crypto/rsa"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/devidp"
)

const audience = "ops-portal"

// start learns the server URL first, because the issuer must be that URL.
func start(t *testing.T) (*devidp.IDP, *httptest.Server) {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	idp, err := devidp.New("http://"+srv.Listener.Addr().String(), audience, devidp.DemoUsers())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	srv.Config.Handler = idp
	srv.Start()
	t.Cleanup(srv.Close)
	return idp, srv
}

func getJSON(t *testing.T, url string, v any) *http.Response {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatalf("decode %s: %v", url, err)
	}
	return resp
}

func fetchKeys(t *testing.T, srv *httptest.Server) jose.JSONWebKeySet {
	t.Helper()
	var set jose.JSONWebKeySet
	getJSON(t, srv.URL+"/jwks", &set)
	return set
}

func TestDiscoveryAndJWKS(t *testing.T) {
	_, srv := start(t)

	var disc map[string]any
	getJSON(t, srv.URL+"/.well-known/openid-configuration", &disc)
	if disc["issuer"] != srv.URL {
		t.Errorf("issuer = %v, want %s", disc["issuer"], srv.URL)
	}
	if disc["dev_issuer"] != true {
		t.Errorf("dev_issuer = %v, want true", disc["dev_issuer"])
	}
	if disc["jwks_uri"] != srv.URL+"/jwks" || disc["token_endpoint"] != srv.URL+"/token" {
		t.Errorf("jwks_uri/token_endpoint = %v / %v", disc["jwks_uri"], disc["token_endpoint"])
	}
	algs, _ := disc["id_token_signing_alg_values_supported"].([]any)
	if len(algs) != 1 || algs[0] != "RS256" {
		t.Errorf("signing algs = %v, want [RS256]", algs)
	}

	set := fetchKeys(t, srv)
	if len(set.Keys) != 1 {
		t.Fatalf("jwks has %d keys, want 1", len(set.Keys))
	}
	key := set.Keys[0]
	if _, ok := key.Key.(*rsa.PublicKey); !ok {
		t.Errorf("key type = %T, want *rsa.PublicKey", key.Key)
	}
	if key.KeyID != "dev-1" {
		t.Errorf("kid = %q, want dev-1", key.KeyID)
	}
}

func TestTokenEndpoint(t *testing.T) {
	_, srv := start(t)

	resp, err := http.PostForm(srv.URL+"/token", url.Values{"username": {"bob"}})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var body struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.TokenType != "Bearer" || body.ExpiresIn != 3600 {
		t.Errorf("token_type/expires_in = %q/%d", body.TokenType, body.ExpiresIn)
	}

	// The token verifies against the published key and has the documented claims.
	tok, err := jwt.ParseSigned(body.AccessToken, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		t.Fatal(err)
	}
	if h := tok.Headers[0]; h.KeyID != "dev-1" || h.ExtraHeaders[jose.HeaderType] != "JWT" {
		t.Errorf("header kid=%q typ=%v", h.KeyID, h.ExtraHeaders[jose.HeaderType])
	}
	var claims map[string]any
	if err := tok.Claims(fetchKeys(t, srv).Keys[0], &claims); err != nil {
		t.Fatalf("signature does not verify against the JWKS: %v", err)
	}
	groups, _ := claims["groups"].([]any)
	if claims["sub"] != "u-bob" || claims["iss"] != srv.URL || claims["aud"] != audience ||
		claims["name"] != "Bob Ivanov" || claims["email"] != "bob@northwind.example" ||
		claims["preferred_username"] != "bob" || len(groups) != 1 || groups[0] != "approvers" {
		t.Errorf("claims = %v", claims)
	}
	exp, iat := claims["exp"].(float64), claims["iat"].(float64)
	if exp-iat != 3600 {
		t.Errorf("exp-iat = %v, want 3600", exp-iat)
	}

	for _, name := range []string{"nobody", ""} {
		resp, err := http.PostForm(srv.URL+"/token", url.Values{"username": {name}})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest || strings.TrimSpace(string(raw)) != `{"error":"invalid_request"}` {
			t.Errorf("username %q: status %d body %s, want 400 invalid_request", name, resp.StatusCode, raw)
		}
	}
}

func TestUsersEndpoint(t *testing.T) {
	_, srv := start(t)

	resp, err := http.Get(srv.URL + "/users")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var users []struct {
		Username string   `json:"username"`
		Name     string   `json:"name"`
		Groups   []string `json:"groups"`
	}
	if err := json.Unmarshal(raw, &users); err != nil {
		t.Fatal(err)
	}
	want := []struct{ username, name, groups string }{
		{"alice", "Alice Petrova", ""},
		{"bob", "Bob Ivanov", "approvers"},
		{"carol", "Carol Dimitrova", "admins"},
	}
	if len(users) != len(want) {
		t.Fatalf("got %d users, want %d", len(users), len(want))
	}
	for n, w := range want {
		if users[n].Username != w.username || users[n].Name != w.name || strings.Join(users[n].Groups, ",") != w.groups {
			t.Errorf("user %d = %+v, want %+v", n, users[n], w)
		}
	}
	// A user without groups has an empty array, not null.
	if !strings.Contains(string(raw), `"username":"alice","name":"Alice Petrova","groups":[]`) {
		t.Errorf("alice should have \"groups\":[], got %s", raw)
	}
}

func TestRoutingUsesMethodAndPath(t *testing.T) {
	_, srv := start(t)

	resp, err := http.Get(srv.URL + "/token")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /token = %d, want 405", resp.StatusCode)
	}
	resp, err = http.Get(srv.URL + "/nope")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /nope = %d, want 404", resp.StatusCode)
	}
}

func TestMintToken(t *testing.T) {
	idp, srv := start(t)
	keys := fetchKeys(t, srv).Keys[0]

	claimsOf := func(raw string) map[string]any {
		t.Helper()
		tok, err := jwt.ParseSigned(raw, []jose.SignatureAlgorithm{jose.RS256})
		if err != nil {
			t.Fatal(err)
		}
		var c map[string]any
		if err := tok.Claims(keys, &c); err != nil {
			t.Fatal(err)
		}
		return c
	}

	raw, err := idp.MintToken("alice", -time.Minute, map[string]any{"aud": "other", "name": nil, "extra": 7})
	if err != nil {
		t.Fatal(err)
	}
	c := claimsOf(raw)
	if c["aud"] != "other" || c["extra"] != float64(7) {
		t.Errorf("override not applied: %v", c)
	}
	if _, has := c["name"]; has {
		t.Errorf("nil value should delete the claim: %v", c)
	}
	if exp := time.Unix(int64(c["exp"].(float64)), 0); !exp.Before(time.Now()) {
		t.Errorf("negative ttl should be in the past, exp = %v", exp)
	}
	if g, ok := c["groups"].([]any); !ok || len(g) != 0 {
		t.Errorf("alice groups = %v, want empty array", c["groups"])
	}

	if _, err := idp.MintToken("nobody", time.Minute, nil); err == nil {
		t.Error("unknown user should fail")
	}
}

func TestNewValidates(t *testing.T) {
	cases := map[string]func() error{
		"no issuer":   func() error { _, err := devidp.New("", audience, nil); return err },
		"no audience": func() error { _, err := devidp.New("http://x", "", nil); return err },
		"duplicate": func() error {
			u := devidp.User{Username: "a", Subject: "s"}
			_, err := devidp.New("http://x", audience, []devidp.User{u, u})
			return err
		},
		"empty subject": func() error {
			_, err := devidp.New("http://x", audience, []devidp.User{{Username: "a"}})
			return err
		},
	}
	for name, f := range cases {
		if f() == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}
