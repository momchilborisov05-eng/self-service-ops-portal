package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/config"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/devidp"
)

// devIssuer serves a devidp issuer on a test server.
func devIssuer(t *testing.T) (*devidp.IDP, string) {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	idp, err := devidp.New("http://"+srv.Listener.Addr().String(), "ops-portal", devidp.DemoUsers())
	if err != nil {
		t.Fatalf("devidp.New: %v", err)
	}
	srv.Config.Handler = idp
	srv.Start()
	t.Cleanup(srv.Close)
	return idp, srv.URL
}

// testConfig is a development config against the issuer. Jira and Rundeck are
// not called while the app starts, so their URLs need not answer.
func testConfig(issuer string) config.Config {
	return config.Config{
		AppEnv: "development", Addr: ":0", CatalogPath: "../../catalog/catalog.json",
		OIDCIssuer: issuer, OIDCAudience: "ops-portal", OIDCAudienceClaim: "aud", OIDCGroupsClaim: "groups",
		JiraBaseURL: "http://127.0.0.1:1", JiraEmail: "bot@northwind.example", JiraAPIToken: "t", JiraServiceDeskID: "1",
		RundeckBaseURL: "http://127.0.0.1:1", RundeckToken: "t", RundeckAPIVersion: 60,
		PollInterval: 5 * time.Second, RunTimeout: time.Hour, StartTimeout: 2 * time.Minute,
	}
}

func TestAppRefusesDevIssuerInProduction(t *testing.T) {
	_, issuer := devIssuer(t)
	cfg := testConfig(issuer)
	cfg.AppEnv = "production"
	a, err := New(context.Background(), cfg, nil, nil)
	if !errors.Is(err, ErrDevIssuerInProduction) {
		t.Fatalf("err = %v, want ErrDevIssuerInProduction", err)
	}
	if a != nil {
		t.Fatalf("New returned an App with the error")
	}
}

func TestAppStartsInDevelopment(t *testing.T) {
	_, issuer := devIssuer(t)
	a, err := New(context.Background(), testConfig(issuer), nil, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if a.Service == nil || a.Poller == nil || a.Handler == nil {
		t.Fatalf("App has a nil part: %+v", a)
	}
	if a.Config.OIDCIssuer != issuer {
		t.Errorf("App.Config.OIDCIssuer = %q, want %q", a.Config.OIDCIssuer, issuer)
	}
	for _, path := range []string{"/healthz", "/readyz"} {
		rec := httptest.NewRecorder()
		a.Handler.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200: %s", path, rec.Code, rec.Body)
		}
	}
}

func TestAppSuggestOfflineWithoutKey(t *testing.T) {
	idp, issuer := devIssuer(t)
	a, err := New(context.Background(), testConfig(issuer), nil, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	tok, err := idp.MintToken("alice", time.Hour, nil)
	if err != nil {
		t.Fatalf("MintToken: %v", err)
	}
	req := httptest.NewRequest("POST", "/api/suggest", strings.NewReader(`{"text":"please restart checkout in prod"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	a.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/suggest = %d: %s", rec.Code, rec.Body)
	}
	var res struct {
		Source        string `json:"source"`
		CatalogItemID string `json:"catalogItemId"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if res.Source != "offline" {
		t.Errorf("source = %q, want offline", res.Source)
	}
	if res.CatalogItemID != "restart-service" {
		t.Errorf("catalogItemId = %q, want restart-service", res.CatalogItemID)
	}
}

func TestAppBadCatalogPath(t *testing.T) {
	cfg := testConfig("http://127.0.0.1:1")
	cfg.CatalogPath = "does/not/exist.json"
	_, err := New(context.Background(), cfg, nil, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "app: load catalog") {
		t.Fatalf("err = %v, want one starting with %q", err, "app: load catalog")
	}
}

func TestAppBuildsPollerWhenDisabled(t *testing.T) {
	_, issuer := devIssuer(t)
	cfg := testConfig(issuer)
	cfg.PollerEnabled = false
	a, err := New(context.Background(), cfg, nil, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if a.Poller == nil {
		t.Fatal("App.Poller is nil with PollerEnabled false")
	}
}

func TestAppVerifierDiscoveryFailureIsWrapped(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	cfg := testConfig("http://127.0.0.1:1")
	_, err := New(ctx, cfg, nil, &http.Client{Timeout: 100 * time.Millisecond})
	if err == nil || !strings.HasPrefix(err.Error(), "app: ") {
		t.Fatalf("err = %v, want one starting with %q", err, "app: ")
	}
}
