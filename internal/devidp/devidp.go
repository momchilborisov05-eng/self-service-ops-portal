// Package devidp is a small OIDC issuer for local development and tests. It
// serves discovery, a JWKS, a token endpoint and a user list, and signs RS256
// access tokens for a fixed set of users. It is not an authentication system:
// anyone who can reach the token endpoint can get a token for any listed user.
package devidp

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

const (
	keyID = "dev-1"
	// tokenTTL is the lifetime of tokens handed out by the token endpoint.
	tokenTTL = time.Hour
)

// User is one account the issuer can mint tokens for.
type User struct {
	Username string
	Subject  string
	Name     string
	Email    string
	Groups   []string
}

// DemoUsers returns alice (no groups), bob (approvers) and carol (admins), in
// that order. Each call returns a fresh slice.
func DemoUsers() []User {
	return []User{
		{Username: "alice", Subject: "u-alice", Name: "Alice Petrova", Email: "alice@northwind.example"},
		{Username: "bob", Subject: "u-bob", Name: "Bob Ivanov", Email: "bob@northwind.example", Groups: []string{"approvers"}},
		{Username: "carol", Subject: "u-carol", Name: "Carol Dimitrova", Email: "carol@northwind.example", Groups: []string{"admins"}},
	}
}

// IDP is the issuer. It is an http.Handler. Everything in it is set in New and
// never changes, so one IDP can serve many requests at once.
type IDP struct {
	issuer   string
	audience string
	users    []User
	byName   map[string]User
	signer   jose.Signer
	jwks     []byte
	mux      *http.ServeMux
}

// New builds an issuer with a fresh RSA 2048 key (kid "dev-1"). The issuer URL
// must be the base URL the handler is served at, with no path: discovery lives
// at issuer + "/.well-known/openid-configuration".
func New(issuer, audience string, users []User) (*IDP, error) {
	if issuer == "" {
		return nil, errors.New("devidp: issuer is required")
	}
	if audience == "" {
		return nil, errors.New("devidp: audience is required")
	}
	i := &IDP{
		issuer:   issuer,
		audience: audience,
		byName:   make(map[string]User, len(users)),
	}
	for _, u := range users {
		if u.Username == "" || u.Subject == "" {
			return nil, errors.New("devidp: every user needs a username and a subject")
		}
		if _, dup := i.byName[u.Username]; dup {
			return nil, fmt.Errorf("devidp: duplicate username %q", u.Username)
		}
		u.Groups = append([]string(nil), u.Groups...)
		i.users = append(i.users, u)
		i.byName[u.Username] = u
	}

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("devidp: generate key: %w", err)
	}
	i.signer, err = jose.NewSigner(
		jose.SigningKey{Algorithm: jose.RS256, Key: &jose.JSONWebKey{Key: priv, KeyID: keyID}},
		(&jose.SignerOptions{}).WithType("JWT"),
	)
	if err != nil {
		return nil, fmt.Errorf("devidp: create signer: %w", err)
	}
	i.jwks, err = json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
		{Key: &priv.PublicKey, KeyID: keyID, Algorithm: string(jose.RS256), Use: "sig"},
	}})
	if err != nil {
		return nil, fmt.Errorf("devidp: encode jwks: %w", err)
	}

	i.mux = http.NewServeMux()
	i.mux.HandleFunc("GET /.well-known/openid-configuration", i.handleDiscovery)
	i.mux.HandleFunc("GET /jwks", i.handleJWKS)
	i.mux.HandleFunc("POST /token", i.handleToken)
	i.mux.HandleFunc("GET /users", i.handleUsers)
	return i, nil
}

// ServeHTTP implements http.Handler.
func (i *IDP) ServeHTTP(w http.ResponseWriter, r *http.Request) { i.mux.ServeHTTP(w, r) }

// MintToken signs an access token for the user, valid for ttl from now (a
// negative ttl gives an already expired token). extra overrides claims; a nil
// value removes the claim.
func (i *IDP) MintToken(username string, ttl time.Duration, extra map[string]any) (string, error) {
	u, ok := i.byName[username]
	if !ok {
		return "", fmt.Errorf("devidp: unknown user %q", username)
	}
	now := time.Now()
	groups := append([]string{}, u.Groups...)
	claims := map[string]any{
		"iss":                i.issuer,
		"sub":                u.Subject,
		"aud":                i.audience,
		"exp":                now.Add(ttl).Unix(),
		"iat":                now.Unix(),
		"name":               u.Name,
		"email":              u.Email,
		"preferred_username": u.Username,
		"groups":             groups,
	}
	for k, v := range extra {
		if v == nil {
			delete(claims, k)
		} else {
			claims[k] = v
		}
	}
	tok, err := jwt.Signed(i.signer).Claims(claims).Serialize()
	if err != nil {
		return "", fmt.Errorf("devidp: sign token: %w", err)
	}
	return tok, nil
}

func (i *IDP) handleDiscovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                i.issuer,
		"jwks_uri":                              i.issuer + "/jwks",
		"token_endpoint":                        i.issuer + "/token",
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"response_types_supported":              []string{"token"},
		"subject_types_supported":               []string{"public"},
		"dev_issuer":                            true,
	})
}

func (i *IDP) handleJWKS(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(i.jwks)
}

func (i *IDP) handleToken(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	name := r.PostForm.Get("username")
	if _, ok := i.byName[name]; !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	tok, err := i.MintToken(name, tokenTTL, nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": tok,
		"token_type":   "Bearer",
		"expires_in":   int(tokenTTL / time.Second),
	})
}

func (i *IDP) handleUsers(w http.ResponseWriter, _ *http.Request) {
	type userJSON struct {
		Username string   `json:"username"`
		Name     string   `json:"name"`
		Groups   []string `json:"groups"`
	}
	out := make([]userJSON, 0, len(i.users))
	for _, u := range i.users {
		g := u.Groups
		if g == nil {
			g = []string{} // a client reads "groups" as an array, never null
		}
		out = append(out, userJSON{Username: u.Username, Name: u.Name, Groups: g})
	}
	writeJSON(w, http.StatusOK, out)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
