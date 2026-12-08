package smoke

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/devstack"
)

const testCatalog = "../../catalog/catalog.json"

func startStack(t *testing.T) *devstack.Stack {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	st, err := devstack.Start(ctx, devstack.Options{
		IDPAddr: ":0", JiraAddr: ":0", RundeckAddr: ":0", APIAddr: ":0",
		CatalogPath: testCatalog, PollInterval: 50 * time.Millisecond,
	})
	if err != nil {
		cancel()
		t.Fatalf("devstack.Start: %v", err)
	}
	t.Cleanup(func() { cancel(); st.Wait() })
	return st
}

func mint(t *testing.T, st *devstack.Stack, user string) string {
	t.Helper()
	tok, err := st.IDP.MintToken(user, time.Hour, nil)
	if err != nil {
		t.Fatalf("MintToken %s: %v", user, err)
	}
	return tok
}

func smokeConfig(t *testing.T, st *devstack.Stack) Config {
	return Config{
		APIBase: st.APIURL, JiraFakeBase: st.JiraURL,
		RequesterToken: mint(t, st, "alice"), ApproverToken: mint(t, st, "bob"),
		Timeout: 20 * time.Second,
	}
}

func restartJobID(t *testing.T) string {
	t.Helper()
	cat, err := catalog.Load(testCatalog)
	if err != nil {
		t.Fatalf("catalog.Load: %v", err)
	}
	it, ok := cat.Item("restart-service")
	if !ok {
		t.Fatal("restart-service not in the catalog")
	}
	return it.Rundeck.JobID
}

func TestSmokeAgainstDevstack(t *testing.T) {
	st := startStack(t)
	if err := Run(context.Background(), smokeConfig(t, st)); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

func TestSmokeReportsUnreachableAPI(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	closed := "http://" + ln.Addr().String()
	ln.Close()

	err = Run(context.Background(), Config{
		APIBase: closed, JiraFakeBase: closed, RequesterToken: "secret-requester-token", ApproverToken: "secret-approver-token",
		Timeout: time.Second, HTTPClient: &http.Client{Timeout: 3 * time.Second},
	})
	if err == nil || !strings.Contains(err.Error(), "scenario 1") {
		t.Fatalf("err = %v, want one naming scenario 1", err)
	}
	if strings.Contains(err.Error(), "secret-requester-token") {
		t.Fatalf("error %q contains the token", err)
	}
}

func TestSmokeReportsFailedRun(t *testing.T) {
	st := startStack(t)
	st.Rundeck.SetOutcome(restartJobID(t), "failed")
	err := Run(context.Background(), smokeConfig(t, st))
	if err == nil || !strings.Contains(err.Error(), "scenario 1") || !strings.Contains(err.Error(), "failed") {
		t.Fatalf("err = %v, want one naming scenario 1 and failed", err)
	}
}

func TestSmokeReportsTimeout(t *testing.T) {
	st := startStack(t)
	st.Rundeck.SetPollsUntilDone(1 << 30)
	cfg := smokeConfig(t, st)
	cfg.Timeout = 500 * time.Millisecond
	start := time.Now()
	err := Run(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "scenario 1") {
		t.Fatalf("err = %v, want one naming scenario 1", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("Run took %v with a 500ms timeout", took)
	}
}

func TestSmokeConfigErrors(t *testing.T) {
	full := Config{APIBase: "http://a", JiraFakeBase: "http://j", RequesterToken: "r", ApproverToken: "b"}
	cases := map[string]func(*Config){
		"APIBase":        func(c *Config) { c.APIBase = "" },
		"JiraFakeBase":   func(c *Config) { c.JiraFakeBase = "" },
		"RequesterToken": func(c *Config) { c.RequesterToken = "" },
		"ApproverToken":  func(c *Config) { c.ApproverToken = "" },
	}
	for name, blank := range cases {
		cfg := full
		blank(&cfg)
		err := Run(context.Background(), cfg)
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s empty: err = %v, want one naming %s", name, err, name)
		}
		if err != nil && strings.Contains(err.Error(), "scenario") {
			t.Errorf("%s empty: err = %v, want a config error before any scenario", name, err)
		}
	}
}

func TestDevTokenFromDevstackIssuer(t *testing.T) {
	st := startStack(t)
	ctx := context.Background()
	tok, err := DevToken(ctx, nil, st.IDPURL, "alice")
	if err != nil {
		t.Fatalf("DevToken: %v", err)
	}
	if tok == "" {
		t.Fatal("DevToken returned an empty token")
	}
	req, _ := http.NewRequest("GET", st.APIURL+"/api/requests?mine=true", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("API with the dev token = %d, want 200", resp.StatusCode)
	}

	if _, err := DevToken(ctx, nil, st.IDPURL, "mallory"); err == nil {
		t.Fatal("DevToken for an unknown user: want an error")
	}
}
