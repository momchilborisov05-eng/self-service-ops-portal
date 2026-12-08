package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/suggest"
)

const (
	casesFile   = "../../eval/suggest_cases.jsonl"
	catalogFile = "../../catalog/catalog.json"
)

func noEnv(string) string { return "" }

func runEval(t *testing.T, getenv func(string) string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut, getenv)
	return code, out.String(), errOut.String()
}

func pct(n, total int) string {
	if total == 0 {
		return "0.0%"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(total))
}

// expectedLines computes the items and fields lines from Evaluate itself.
func expectedLines(t *testing.T, s func(*catalog.Catalog) suggest.Suggester) (items, fields string, total int) {
	t.Helper()
	cat, err := catalog.Load(catalogFile)
	if err != nil {
		t.Fatal(err)
	}
	cases, err := suggest.LoadCases(casesFile)
	if err != nil {
		t.Fatal(err)
	}
	r := suggest.Evaluate(context.Background(), s(cat), cat, cases)
	return fmt.Sprintf("items: %d/%d (%s)", r.ItemCorrect, r.Total, pct(r.ItemCorrect, r.Total)),
		fmt.Sprintf("fields: %d/%d (%s)", r.FieldCorrect, r.FieldTotal, pct(r.FieldCorrect, r.FieldTotal)),
		r.Total
}

func TestOfflineRunMatchesEvaluate(t *testing.T) {
	code, out, errOut := runEval(t, noEnv, "-cases", casesFile, "-catalog", catalogFile)
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	items, fields, _ := expectedLines(t, func(c *catalog.Catalog) suggest.Suggester { return suggest.NewOffline(c) })
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 3 || lines[0] != "source: offline" || lines[1] != items || lines[2] != fields {
		t.Fatalf("output:\n%s\nwant source: offline, %q, %q first", out, items, fields)
	}
	if strings.Contains(out, "answered by") {
		t.Errorf("offline run prints an answered-by line:\n%s", out)
	}
	for _, l := range lines[3:] {
		if !strings.HasPrefix(l, "miss: ") {
			t.Errorf("unexpected line %q", l)
		}
	}
}

func TestLiveWithoutKeyExits2(t *testing.T) {
	code, out, errOut := runEval(t, noEnv, "-live", "-cases", casesFile, "-catalog", catalogFile)
	if code != 2 || out != "" || strings.TrimSpace(errOut) != "ANTHROPIC_API_KEY is not set" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestBadFlagExits2(t *testing.T) {
	if code, _, errOut := runEval(t, noEnv, "-nope"); code != 2 || errOut == "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if code, _, _ := runEval(t, noEnv, "extra"); code != 2 {
		t.Fatalf("positional argument: exit %d", code)
	}
}

func TestUnreadableCasesExits1(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.jsonl")
	code, out, errOut := runEval(t, noEnv, "-cases", missing, "-catalog", catalogFile)
	if code != 1 || out != "" || errOut == "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestUnreadableCatalogExits1(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.json")
	if code, _, errOut := runEval(t, noEnv, "-cases", casesFile, "-catalog", missing); code != 1 || errOut == "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
}

func TestEmptyCasesPrintZeroPercent(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty.jsonl")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := runEval(t, noEnv, "-cases", empty, "-catalog", catalogFile)
	if code != 0 || !strings.Contains(out, "items: 0/0 (0.0%)") || !strings.Contains(out, "fields: 0/0 (0.0%)") {
		t.Fatalf("exit %d, output:\n%s", code, out)
	}
}

// TestLiveAgainstFake points the SDK at a fake server through ANTHROPIC_BASE_URL
// (which the SDK reads) and never reaches the real API.
func TestLiveAgainstFake(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_PROFILE", "ANTHROPIC_CUSTOM_HEADERS"} {
		t.Setenv(k, "")
	}
	answer := `{"catalogItemId":"restart-service","fields":[{"name":"service","value":"checkout-api"}],"confidence":0.9,"explanation":"restart"}`
	body := fmt.Sprintf(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":%q}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`, answer)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)

	getenv := func(k string) string {
		if k == "ANTHROPIC_API_KEY" {
			return "test-key-not-real"
		}
		return ""
	}
	code, out, errOut := runEval(t, getenv, "-live", "-cases", casesFile, "-catalog", catalogFile)
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	_, _, total := expectedLines(t, func(c *catalog.Catalog) suggest.Suggester { return suggest.NewOffline(c) })
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 4 || lines[0] != "source: claude" ||
		!strings.HasPrefix(lines[1], "items: ") || !strings.HasPrefix(lines[2], "fields: ") ||
		lines[3] != fmt.Sprintf("answered by: claude %d, offline 0", total) {
		t.Fatalf("output:\n%s", out)
	}
	if strings.Contains(out, "test-key-not-real") {
		t.Errorf("the key is printed")
	}
}
