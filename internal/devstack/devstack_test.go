package devstack

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/auth"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/devidp"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
)

const testCatalog = "../../catalog/catalog.json"

// startStack starts a stack on free ports and stops it when the test ends.
func startStack(t *testing.T, o Options) (*Stack, context.CancelFunc) {
	t.Helper()
	o.IDPAddr, o.JiraAddr, o.RundeckAddr, o.APIAddr = ":0", ":0", ":0", ":0"
	if o.CatalogPath == "" {
		o.CatalogPath = testCatalog
	}
	ctx, cancel := context.WithCancel(context.Background())
	st, err := Start(ctx, o)
	if err != nil {
		cancel()
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { cancel(); st.Wait() })
	return st, cancel
}

func get(t *testing.T, url string) int {
	t.Helper()
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestDevstackServes(t *testing.T) {
	st, _ := startStack(t, Options{})
	if got := get(t, st.APIURL+"/healthz"); got != http.StatusOK {
		t.Errorf("API /healthz = %d, want 200", got)
	}
	if got := get(t, st.IDPURL+"/.well-known/openid-configuration"); got != http.StatusOK {
		t.Errorf("IDP discovery = %d, want 200", got)
	}
	if got := get(t, st.JiraURL+"/__fake/calls"); got != http.StatusOK {
		t.Errorf("Jira fake calls = %d, want 200", got)
	}
	if got := get(t, st.RundeckURL+"/__fake/calls"); got != http.StatusOK {
		t.Errorf("Rundeck fake calls = %d, want 200", got)
	}
	for name, u := range map[string]string{"IDPURL": st.IDPURL, "JiraURL": st.JiraURL, "RundeckURL": st.RundeckURL, "APIURL": st.APIURL} {
		parsed, err := url.Parse(u)
		if err != nil || parsed.Scheme != "http" || parsed.Hostname() != "localhost" || parsed.Port() == "" || parsed.Port() == "0" {
			t.Errorf("%s = %q, want http://localhost:<port>", name, u)
		}
	}
}

func TestDevstackSeed(t *testing.T) {
	// A long interval: the poller makes its first pass at once and then waits,
	// so the PollOnce calls below decide the outcome.
	st, _ := startStack(t, Options{Seed: true, PollInterval: time.Hour})
	ctx := context.Background()
	users := devidp.DemoUsers()
	alice := auth.Principal{Subject: users[0].Subject, Name: users[0].Name, Email: users[0].Email}

	list, err := st.Service.ListMine(ctx, alice)
	if err != nil {
		t.Fatalf("ListMine: %v", err)
	}
	if len(list) != 5 {
		t.Fatalf("alice has %d requests, want 5", len(list))
	}

	count := map[requests.Status]int{}
	var stagingID string
	for _, r := range list {
		count[r.Status]++
		if r.CatalogItemID == "restart-service" && r.Fields["environment"] == "staging" {
			stagingID = r.ID
			if r.Fields["service"] != "search-indexer" {
				t.Errorf("staging restart service = %v, want search-indexer", r.Fields["service"])
			}
		}
	}
	if count[requests.StatusPendingApproval] != 2 || count[requests.StatusRejected] != 1 || count[requests.StatusCancelled] != 1 {
		t.Errorf("statuses = %v, want 2 pending_approval, 1 rejected, 1 cancelled", count)
	}
	if stagingID == "" {
		t.Fatal("no staging restart among the seeded requests")
	}

	for _, r := range list {
		switch r.CatalogItemID {
		case "dev-environment":
			if r.Status != requests.StatusRejected {
				t.Errorf("dev environment status = %s, want rejected", r.Status)
			}
			_, evs, err := st.Service.Get(ctx, alice, r.ID)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			last := evs[len(evs)-1]
			if last.ActorSub != "u-bob" || last.Comment != "Please use 24 hours" {
				t.Errorf("last event = %+v, want bob rejecting with the comment", last)
			}
		case "rotate-secret":
			if r.Status != requests.StatusCancelled {
				t.Errorf("rotate secret status = %s, want cancelled", r.Status)
			}
		case "access-request":
			if r.Status != requests.StatusPendingApproval || r.Fields["application"] != "billing-db" {
				t.Errorf("access request = %s %v, want pending billing-db", r.Status, r.Fields)
			}
		}
	}

	var status requests.Status
	for range 3 {
		if _, err := st.Service.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce: %v", err)
		}
		r, _, err := st.Service.Get(ctx, alice, stagingID)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if status = r.Status; status == requests.StatusSucceeded {
			break
		}
	}
	if status != requests.StatusSucceeded {
		t.Fatalf("staging restart is %s after 3 PollOnce calls, want succeeded", status)
	}
}

func TestDevstackStopsWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, err := Start(ctx, Options{
		IDPAddr: ":0", JiraAddr: ":0", RundeckAddr: ":0", APIAddr: ":0",
		CatalogPath: testCatalog, PollInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	apiHost := strings.TrimPrefix(st.APIURL, "http://localhost")

	cancel()
	done := make(chan struct{})
	go func() {
		st.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Wait did not return within 10 s after ctx ended")
	}

	conn, err := net.DialTimeout("tcp", "127.0.0.1"+apiHost, 3*time.Second)
	if err == nil {
		conn.Close()
		t.Fatal("the API port still accepts connections after the stack stopped")
	}
}

func TestLoopbackAddr(t *testing.T) {
	cases := map[string]string{
		"":               "127.0.0.1:0",
		":0":             "127.0.0.1:0",
		":9000":          "127.0.0.1:9000",
		"127.0.0.1:9000": "127.0.0.1:9000",
		"0.0.0.0:9000":   "0.0.0.0:9000",
		"localhost:8080": "localhost:8080",
		"[::1]:9000":     "[::1]:9000",
	}
	for in, want := range cases {
		if got := loopbackAddr(in); got != want {
			t.Errorf("loopbackAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestListenBindsLoopback(t *testing.T) {
	ln, err := Listen(":0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()
	if ip := ln.Addr().(*net.TCPAddr).IP; !ip.Equal(net.IPv4(127, 0, 0, 1)) {
		t.Fatalf("Listen(\":0\") bound %v, want 127.0.0.1", ip)
	}
}

func TestDevstackPortInUse(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer busy.Close()
	addr := busy.Addr().String()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, err := Start(ctx, Options{IDPAddr: ":0", JiraAddr: ":0", RundeckAddr: ":0", APIAddr: addr, CatalogPath: testCatalog})
	if err == nil {
		cancel()
		st.Wait()
		t.Fatal("Start on a busy port: want an error")
	}
	if !strings.Contains(err.Error(), addr) {
		t.Fatalf("err = %v, want it to name %s", err, addr)
	}
}

func TestDevstackBadCatalogStopsEverything(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := Start(ctx, Options{IDPAddr: ":0", JiraAddr: ":0", RundeckAddr: ":0", APIAddr: ":0", CatalogPath: "missing.json"})
	if err == nil || !strings.Contains(err.Error(), "load catalog") {
		t.Fatalf("err = %v, want a load catalog error", err)
	}
}
