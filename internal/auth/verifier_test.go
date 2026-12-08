// These tests live in package auth_test so they can use internal/devidp
// without an import cycle.
package auth_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/auth"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/devidp"
)

const audience = "ops-portal"

// startIDP learns the server URL first, because the issuer must be that URL.
func startIDP(t *testing.T) (*devidp.IDP, *httptest.Server) {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	idp, err := devidp.New("http://"+srv.Listener.Addr().String(), audience, devidp.DemoUsers())
	if err != nil {
		t.Fatalf("devidp.New: %v", err)
	}
	srv.Config.Handler = idp
	srv.Start()
	t.Cleanup(srv.Close)
	return idp, srv
}

// newVerifier builds a verifier for srv; tweak may change the config.
func newVerifier(t *testing.T, srv *httptest.Server, tweak func(*auth.Config)) *auth.Verifier {
	t.Helper()
	cfg := auth.Config{Issuer: srv.URL, Audience: audience}
	if tweak != nil {
		tweak(&cfg)
	}
	v, err := auth.NewVerifier(context.Background(), cfg)
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}
	return v
}

func mint(t *testing.T, idp *devidp.IDP, user string, ttl time.Duration, extra map[string]any) string {
	t.Helper()
	tok, err := idp.MintToken(user, ttl, extra)
	if err != nil {
		t.Fatalf("MintToken: %v", err)
	}
	return tok
}

func TestVerifiesDevToken(t *testing.T) {
	idp, srv := startIDP(t)
	v := newVerifier(t, srv, nil)

	got, err := v.Verify(context.Background(), mint(t, idp, "alice", time.Hour, nil))
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	want := auth.Principal{Subject: "u-alice", Name: "Alice Petrova", Email: "alice@northwind.example", Groups: nil}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("principal = %#v, want %#v", got, want)
	}

	bob, err := v.Verify(context.Background(), mint(t, idp, "bob", time.Hour, nil))
	if err != nil {
		t.Fatalf("Verify bob: %v", err)
	}
	if !bob.IsApprover() || bob.IsAdmin() || bob.Subject != "u-bob" {
		t.Errorf("bob = %#v", bob)
	}
}

func TestRejectsExpired(t *testing.T) {
	idp, srv := startIDP(t)
	v := newVerifier(t, srv, nil)
	if _, err := v.Verify(context.Background(), mint(t, idp, "alice", -time.Minute, nil)); !errors.Is(err, auth.ErrInvalidToken) {
		t.Errorf("err = %v, want ErrInvalidToken", err)
	}
}

func TestUsesInjectedClock(t *testing.T) {
	idp, srv := startIDP(t)
	later := time.Now().Add(2 * time.Hour)
	v := newVerifier(t, srv, func(c *auth.Config) { c.Now = func() time.Time { return later } })
	if _, err := v.Verify(context.Background(), mint(t, idp, "alice", time.Hour, nil)); !errors.Is(err, auth.ErrInvalidToken) {
		t.Errorf("token valid for 1h checked 2h from now: err = %v, want ErrInvalidToken", err)
	}
}

func TestRejectsWrongAudience(t *testing.T) {
	idp, srv := startIDP(t)
	v := newVerifier(t, srv, nil)
	tok := mint(t, idp, "alice", time.Hour, map[string]any{"aud": "other"})
	if _, err := v.Verify(context.Background(), tok); !errors.Is(err, auth.ErrInvalidToken) {
		t.Errorf("err = %v, want ErrInvalidToken", err)
	}
}

func TestRejectsOtherIssuer(t *testing.T) {
	_, srv := startIDP(t)
	otherIDP, _ := startIDP(t) // different issuer URL and different key
	v := newVerifier(t, srv, nil)
	if _, err := v.Verify(context.Background(), mint(t, otherIDP, "alice", time.Hour, nil)); !errors.Is(err, auth.ErrInvalidToken) {
		t.Errorf("err = %v, want ErrInvalidToken", err)
	}
}

func TestRejectsTamperedSignature(t *testing.T) {
	idp, srv := startIDP(t)
	v := newVerifier(t, srv, nil)
	tok := mint(t, idp, "alice", time.Hour, nil)

	// Change one character in the middle of the signature segment.
	i := strings.LastIndex(tok, ".") + 40
	repl := byte('A')
	if tok[i] == 'A' {
		repl = 'B'
	}
	tampered := tok[:i] + string(repl) + tok[i+1:]
	if _, err := v.Verify(context.Background(), tampered); !errors.Is(err, auth.ErrInvalidToken) {
		t.Errorf("err = %v, want ErrInvalidToken", err)
	}
}

func TestRejectsAlgNone(t *testing.T) {
	_, srv := startIDP(t)
	v := newVerifier(t, srv, nil)
	payload, _ := json.Marshal(map[string]any{
		"iss": srv.URL, "sub": "u-carol", "aud": audience, "groups": []string{"admins"},
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	tok := "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(payload) + "."
	if _, err := v.Verify(context.Background(), tok); !errors.Is(err, auth.ErrInvalidToken) {
		t.Errorf("err = %v, want ErrInvalidToken", err)
	}
}

func TestRejectsMissingSubject(t *testing.T) {
	idp, srv := startIDP(t)
	v := newVerifier(t, srv, nil)
	tok := mint(t, idp, "alice", time.Hour, map[string]any{"sub": nil})
	if _, err := v.Verify(context.Background(), tok); !errors.Is(err, auth.ErrInvalidToken) {
		t.Errorf("err = %v, want ErrInvalidToken", err)
	}
}

func TestEmptyAndMalformedTokens(t *testing.T) {
	_, srv := startIDP(t)
	v := newVerifier(t, srv, nil)
	for _, raw := range []string{"", " ", "garbage", "a.b.c", "Bearer abc"} {
		if _, err := v.Verify(context.Background(), raw); !errors.Is(err, auth.ErrInvalidToken) {
			t.Errorf("Verify(%q) err = %v, want ErrInvalidToken", raw, err)
		}
	}
}

func TestErrorsNeverContainTheToken(t *testing.T) {
	idp, srv := startIDP(t)
	otherIDP, _ := startIDP(t)
	v := newVerifier(t, srv, nil)

	tampered := func() string {
		tok := mint(t, idp, "alice", time.Hour, nil)
		i := strings.LastIndex(tok, ".") + 40
		repl := byte('A')
		if tok[i] == 'A' {
			repl = 'B'
		}
		return tok[:i] + string(repl) + tok[i+1:]
	}
	tokens := map[string]string{
		"expired":        mint(t, idp, "alice", -time.Minute, nil),
		"wrong audience": mint(t, idp, "alice", time.Hour, map[string]any{"aud": "other"}),
		"other issuer":   mint(t, otherIDP, "alice", time.Hour, nil),
		"tampered":       tampered(),
		"no subject":     mint(t, idp, "alice", time.Hour, map[string]any{"sub": nil}),
		"malformed":      "not-a-jwt-but-a-secret-value",
	}
	for name, tok := range tokens {
		_, err := v.Verify(context.Background(), tok)
		if !errors.Is(err, auth.ErrInvalidToken) {
			t.Errorf("%s: err = %v, want ErrInvalidToken", name, err)
			continue
		}
		msg := err.Error()
		if strings.Contains(msg, tok) {
			t.Errorf("%s: error contains the whole token", name)
		}
		for _, part := range strings.Split(tok, ".") {
			if len(part) >= 8 && strings.Contains(msg, part) {
				t.Errorf("%s: error contains a token segment: %s", name, msg)
			}
		}
	}
}

func TestClientIDAudienceClaim(t *testing.T) {
	idp, srv := startIDP(t)
	v := newVerifier(t, srv, func(c *auth.Config) { c.AudienceClaim = "client_id" })

	ok := mint(t, idp, "alice", time.Hour, map[string]any{"aud": nil, "client_id": audience})
	if _, err := v.Verify(context.Background(), ok); err != nil {
		t.Errorf("client_id %q: %v", audience, err)
	}
	bad := mint(t, idp, "alice", time.Hour, map[string]any{"aud": nil, "client_id": "x"})
	if _, err := v.Verify(context.Background(), bad); !errors.Is(err, auth.ErrInvalidToken) {
		t.Errorf("client_id x: err = %v, want ErrInvalidToken", err)
	}
	missing := mint(t, idp, "alice", time.Hour, map[string]any{"aud": nil})
	if _, err := v.Verify(context.Background(), missing); !errors.Is(err, auth.ErrInvalidToken) {
		t.Errorf("no client_id: err = %v, want ErrInvalidToken", err)
	}
	notString := mint(t, idp, "alice", time.Hour, map[string]any{"aud": nil, "client_id": []string{audience}})
	if _, err := v.Verify(context.Background(), notString); !errors.Is(err, auth.ErrInvalidToken) {
		t.Errorf("client_id as array: err = %v, want ErrInvalidToken", err)
	}
}

func TestCognitoGroupsClaim(t *testing.T) {
	idp, srv := startIDP(t)
	v := newVerifier(t, srv, func(c *auth.Config) { c.GroupsClaim = "cognito:groups" })

	tok := mint(t, idp, "alice", time.Hour, map[string]any{"cognito:groups": []string{"approvers"}, "groups": nil})
	p, err := v.Verify(context.Background(), tok)
	if err != nil {
		t.Fatal(err)
	}
	if !p.IsApprover() {
		t.Errorf("principal = %#v, want approver", p)
	}

	// With the default claim name the cognito claim is not read.
	d := newVerifier(t, srv, nil)
	p, err = d.Verify(context.Background(), tok)
	if err != nil {
		t.Fatal(err)
	}
	if p.IsApprover() {
		t.Errorf("default verifier granted a group from cognito:groups: %#v", p)
	}
}

func TestGroupsFailSafe(t *testing.T) {
	idp, srv := startIDP(t)
	v := newVerifier(t, srv, nil)
	cases := []struct {
		name   string
		claim  any // nil means the claim is absent
		groups []string
	}{
		{"array of strings", []string{"approvers", "admins"}, []string{"approvers", "admins"}},
		{"missing", nil, nil},
		{"string, not array", "approvers", nil},
		{"object", map[string]any{"approvers": true}, nil},
		{"number", 5, nil},
		{"empty array", []string{}, nil},
		{"mixed array", []any{"approvers", 5}, nil},
		{"array with null", []any{"admins", nil}, nil},
		{"array of numbers", []any{1, 2}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Start from bob (who has a group) so "missing" really deletes one.
			tok := mint(t, idp, "bob", time.Hour, map[string]any{"groups": c.claim})
			p, err := v.Verify(context.Background(), tok)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(p.Groups, c.groups) {
				t.Errorf("Groups = %#v, want %#v", p.Groups, c.groups)
			}
		})
	}
}

func TestNameFallback(t *testing.T) {
	idp, srv := startIDP(t)
	v := newVerifier(t, srv, nil)
	cases := []struct {
		name  string
		extra map[string]any
		want  string
		email string
	}{
		{"name", nil, "Alice Petrova", "alice@northwind.example"},
		{"no name uses preferred_username", map[string]any{"name": nil}, "alice", "alice@northwind.example"},
		{"empty name is skipped", map[string]any{"name": ""}, "alice", "alice@northwind.example"},
		{"no name, no preferred_username uses username", map[string]any{"name": nil, "preferred_username": nil, "username": "alice.p"}, "alice.p", "alice@northwind.example"},
		{"neither uses email", map[string]any{"name": nil, "preferred_username": nil}, "alice@northwind.example", "alice@northwind.example"},
		{"none uses sub", map[string]any{"name": nil, "preferred_username": nil, "email": nil}, "u-alice", ""},
		{"non-string name is skipped", map[string]any{"name": 42}, "alice", "alice@northwind.example"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, err := v.Verify(context.Background(), mint(t, idp, "alice", time.Hour, c.extra))
			if err != nil {
				t.Fatal(err)
			}
			if p.Name != c.want || p.Email != c.email || p.Subject != "u-alice" {
				t.Errorf("principal = %#v, want name %q email %q", p, c.want, c.email)
			}
		})
	}
}

func TestDevIssuerFlag(t *testing.T) {
	_, srv := startIDP(t)
	if !newVerifier(t, srv, nil).DevIssuer() {
		t.Error("DevIssuer() = false for devidp, want true")
	}

	plain := httptest.NewUnstartedServer(nil)
	plainURL := "http://" + plain.Listener.Addr().String()
	plain.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": plainURL, "jwks_uri": plainURL + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	plain.Start()
	t.Cleanup(plain.Close)
	v, err := auth.NewVerifier(context.Background(), auth.Config{Issuer: plainURL, Audience: audience})
	if err != nil {
		t.Fatal(err)
	}
	if v.DevIssuer() {
		t.Error("DevIssuer() = true for a discovery document without the key, want false")
	}
}

func TestDiscoveryRetries(t *testing.T) {
	srv := httptest.NewUnstartedServer(nil)
	idp, err := devidp.New("http://"+srv.Listener.Addr().String(), audience, devidp.DemoUsers())
	if err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/openid-configuration" && hits.Add(1) <= 2 {
			http.Error(w, "warming up", http.StatusServiceUnavailable)
			return
		}
		idp.ServeHTTP(w, r)
	})
	srv.Start()
	t.Cleanup(srv.Close)

	v, err := auth.NewVerifier(context.Background(), auth.Config{Issuer: srv.URL, Audience: audience})
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}
	if got := hits.Load(); got != 3 {
		t.Errorf("discovery hits = %d, want 3", got)
	}
	if _, err := v.Verify(context.Background(), mint(t, idp, "alice", time.Hour, nil)); err != nil {
		t.Errorf("Verify after retries: %v", err)
	}
}

func TestDiscoveryStopsWhenContextIsCancelled(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := auth.NewVerifier(ctx, auth.Config{Issuer: srv.URL, Audience: audience})
	if err == nil {
		t.Fatal("expected an error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want it to wrap context.Canceled", err)
	}
	if errors.Is(err, auth.ErrInvalidToken) {
		t.Errorf("discovery error must not be ErrInvalidToken: %v", err)
	}
}

func TestDiscoveryStopsAfterDiscoveryWait(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)

	// A 1ns wait has already run out, so no real time passes.
	_, err := auth.NewVerifier(context.Background(), auth.Config{
		Issuer: srv.URL, Audience: audience, DiscoveryWait: time.Nanosecond,
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want it to wrap context.DeadlineExceeded", err)
	}
	if errors.Is(err, auth.ErrInvalidToken) {
		t.Errorf("discovery error must not be ErrInvalidToken: %v", err)
	}
}

func TestIssuerMismatchFailsWithoutRetrying(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": "https://elsewhere.example"})
	}))
	t.Cleanup(srv.Close)

	_, err := auth.NewVerifier(context.Background(), auth.Config{Issuer: srv.URL, Audience: audience})
	if err == nil {
		t.Fatal("expected an error")
	}
	if hits.Load() != 1 {
		t.Errorf("discovery hits = %d, want 1 (a wrong issuer is a configuration error)", hits.Load())
	}
}

func TestNewVerifierRejectsBadConfig(t *testing.T) {
	cases := map[string]auth.Config{
		"no issuer":     {Audience: audience},
		"no audience":   {Issuer: "http://127.0.0.1:1"},
		"bad aud claim": {Issuer: "http://127.0.0.1:1", Audience: audience, AudienceClaim: "azp"},
	}
	for name, cfg := range cases {
		if _, err := auth.NewVerifier(context.Background(), cfg); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// The context given to NewVerifier bounds discovery only. The signing keys are
// fetched on the first Verify, after that context is gone.
func TestCancellingConstructionContextDoesNotBreakVerify(t *testing.T) {
	idp, srv := startIDP(t)
	ctx, cancel := context.WithCancel(context.Background())
	v, err := auth.NewVerifier(ctx, auth.Config{Issuer: srv.URL, Audience: audience})
	if err != nil {
		t.Fatal(err)
	}
	cancel()

	p, err := v.Verify(context.Background(), mint(t, idp, "carol", time.Hour, nil))
	if err != nil {
		t.Fatalf("Verify after cancel: %v", err)
	}
	if !p.IsAdmin() {
		t.Errorf("principal = %#v, want admin", p)
	}
}

func TestVerifyIsSafeForConcurrentUse(t *testing.T) {
	idp, srv := startIDP(t)
	v := newVerifier(t, srv, nil)
	tok := mint(t, idp, "bob", time.Hour, nil)

	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := v.Verify(context.Background(), tok)
			if err == nil && p.Subject != "u-bob" {
				err = errors.New("wrong subject " + p.Subject)
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
}

func TestPrincipalContextRoundTrip(t *testing.T) {
	if _, ok := auth.FromContext(context.Background()); ok {
		t.Error("empty context should carry no principal")
	}
	want := auth.Principal{Subject: "u-bob", Name: "Bob Ivanov", Email: "bob@northwind.example", Groups: []string{"approvers"}}
	got, ok := auth.FromContext(auth.WithPrincipal(context.Background(), want))
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("FromContext = %#v, %v; want %#v, true", got, ok, want)
	}
}
