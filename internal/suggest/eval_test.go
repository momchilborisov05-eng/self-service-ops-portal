package suggest

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
)

// offlineItemAccuracyFloor is the lowest item accuracy the offline suggester
// may score on eval/suggest_cases.jsonl: the measured value minus 0.05,
// rounded down to 2 decimals. Measured on 2026-12-08 on the 30-case demo set:
// item accuracy 20/30 (0.6667), field accuracy 37/61 (0.6066).
const offlineItemAccuracyFloor = 0.61

const repoCases = "../../eval/suggest_cases.jsonl"

// stub answers each text with a fixed Result.
type stub map[string]Result

func (s stub) Suggest(_ context.Context, text string) Result { return s[text] }

func TestEvaluateCountsHitsAndMisses(t *testing.T) {
	c := loadTestCatalog(t)
	cases := []Case{
		{Text: "a", Item: "restart-service", Fields: map[string]any{"service": "checkout-api", "environment": "production"}},
		{Text: "b", Item: "rotate-secret", Fields: map[string]any{"service": "billing-worker"}},
	}
	s := stub{
		"a": {CatalogItemID: "restart-service", Fields: map[string]any{"service": "checkout-api", "environment": "production"}},
		"b": {CatalogItemID: "restart-service", Fields: map[string]any{"service": "billing-worker"}},
	}
	r := Evaluate(context.Background(), s, c, cases)
	if r.Total != 2 || r.ItemCorrect != 1 || math.Abs(r.ItemAccuracy-0.5) > tolerance {
		t.Fatalf("report = %+v", r)
	}
	if len(r.Misses) != 1 || r.Misses[0].Text != "b" || r.Misses[0].WantItem != "rotate-secret" || r.Misses[0].GotItem != "restart-service" {
		t.Fatalf("misses = %+v", r.Misses)
	}
	if r.FieldTotal != 3 || r.FieldCorrect != 2 {
		t.Fatalf("fields %d/%d, want 2/3", r.FieldCorrect, r.FieldTotal)
	}
}

func TestEvaluateWrongItemMakesEveryFieldWrong(t *testing.T) {
	c := loadTestCatalog(t)
	cases := []Case{{
		Text: "rotate it", Item: "rotate-secret",
		Fields: map[string]any{"service": "checkout-api", "environment": "production"},
	}}
	s := stub{"rotate it": {
		CatalogItemID: "restart-service",
		Fields:        map[string]any{"service": "checkout-api", "environment": "production"},
	}}
	r := Evaluate(context.Background(), s, c, cases)
	if r.FieldTotal != 2 || r.FieldCorrect != 0 {
		t.Fatalf("fields %d/%d, want 0/2", r.FieldCorrect, r.FieldTotal)
	}
	if len(r.Misses) != 1 || !reflect.DeepEqual(r.Misses[0].WrongFields, []string{"environment", "service"}) {
		t.Fatalf("misses = %+v", r.Misses)
	}
}

func TestEvaluateFieldComparison(t *testing.T) {
	c := loadTestCatalog(t)
	cases := []Case{
		// Expected values are normalized: JSON number 12 -> int, "prod" -> production.
		{Text: "ok", Item: "dev-environment", Fields: map[string]any{"ttl_hours": float64(12), "size": "s", "name": "box-one"}},
		// Right item, one field wrong, one missing; WrongFields sorted by name.
		{Text: "bad", Item: "restart-service", Fields: map[string]any{"service": "notifications", "environment": "prod"}},
		// Right item with a wrong field and a right one; later in case order.
		{Text: "bad2", Item: "access-request", Fields: map[string]any{"role": "read", "duration_days": 7}},
	}
	s := stub{
		"ok":   {CatalogItemID: "dev-environment", Fields: map[string]any{"ttl_hours": 12, "size": "S", "name": "box-one"}},
		"bad":  {CatalogItemID: "restart-service", Fields: map[string]any{"service": "checkout-api"}},
		"bad2": {CatalogItemID: "access-request", Fields: map[string]any{"role": "read", "duration_days": 8}},
	}
	r := Evaluate(context.Background(), s, c, cases)
	if r.Total != 3 || r.ItemCorrect != 3 || r.ItemAccuracy != 1 {
		t.Fatalf("report = %+v", r)
	}
	if r.FieldTotal != 7 || r.FieldCorrect != 4 {
		t.Fatalf("fields %d/%d, want 4/7", r.FieldCorrect, r.FieldTotal)
	}
	if len(r.Misses) != 2 || r.Misses[0].Text != "bad" || r.Misses[1].Text != "bad2" {
		t.Fatalf("misses = %+v", r.Misses)
	}
	if !reflect.DeepEqual(r.Misses[0].WrongFields, []string{"environment", "service"}) {
		t.Fatalf("wrong fields = %v", r.Misses[0].WrongFields)
	}
	if !reflect.DeepEqual(r.Misses[1].WrongFields, []string{"duration_days"}) {
		t.Fatalf("wrong fields = %v", r.Misses[1].WrongFields)
	}
}

func TestEvaluateNoneCase(t *testing.T) {
	c := loadTestCatalog(t)
	cases := []Case{
		{Text: "lunch?", Item: "", Fields: map[string]any{}},
		{Text: "also lunch?", Item: "", Fields: nil},
	}
	s := stub{"lunch?": {}, "also lunch?": {CatalogItemID: "restart-service"}}
	r := Evaluate(context.Background(), s, c, cases)
	if r.ItemCorrect != 1 || r.FieldTotal != 0 || len(r.Misses) != 1 || r.Misses[0].Text != "also lunch?" {
		t.Fatalf("report = %+v", r)
	}
}

func TestEvaluateEmptyIsNotNaN(t *testing.T) {
	r := Evaluate(context.Background(), stub{}, loadTestCatalog(t), nil)
	if r.Total != 0 || r.ItemAccuracy != 0 || r.FieldAccuracy != 0 || math.IsNaN(r.ItemAccuracy) || math.IsNaN(r.FieldAccuracy) {
		t.Fatalf("report = %+v", r)
	}
	if r.Misses == nil || len(r.Misses) != 0 {
		t.Fatalf("misses = %#v", r.Misses)
	}
	// Cases that list no fields leave FieldTotal at 0.
	r = Evaluate(context.Background(), stub{"x": {}}, loadTestCatalog(t), []Case{{Text: "x"}})
	if r.Total != 1 || r.ItemAccuracy != 1 || r.FieldAccuracy != 0 || math.IsNaN(r.FieldAccuracy) {
		t.Fatalf("report = %+v", r)
	}
}

func writeCases(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "cases.jsonl")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadCasesSkipsBlankLines(t *testing.T) {
	p := writeCases(t, "\n{\"text\":\"a\",\"item\":\"\",\"fields\":{}}\n   \n\r\n{\"text\":\"b\",\"item\":\"rotate-secret\",\"fields\":{\"service\":\"notifications\"}}\n\n")
	cases, err := LoadCases(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 2 || cases[0].Text != "a" || cases[1].Item != "rotate-secret" || cases[1].Fields["service"] != "notifications" {
		t.Fatalf("cases = %+v", cases)
	}
}

func TestLoadCasesMalformedLineNamesLineNumber(t *testing.T) {
	p := writeCases(t, "{\"text\":\"a\",\"item\":\"\",\"fields\":{}}\n\n{not json}\n")
	_, err := LoadCases(p)
	if err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("err = %v, want one naming line 3", err)
	}
}

func TestLoadCasesMissingFile(t *testing.T) {
	if _, err := LoadCases(filepath.Join(t.TempDir(), "nope.jsonl")); err == nil {
		t.Fatal("want an error")
	}
}

func TestLoadCasesRepoFile(t *testing.T) {
	raw, err := os.ReadFile(repoCases)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(raw) {
		t.Fatal("eval file is not valid UTF-8")
	}
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		t.Fatal("eval file starts with a BOM")
	}
	cases, err := LoadCases(repoCases)
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 30 {
		t.Fatalf("%d cases, want 30", len(cases))
	}
	c := loadTestCatalog(t)
	perItem := map[string]int{}
	for i, cs := range cases {
		line := i + 1
		if strings.TrimSpace(cs.Text) == "" {
			t.Errorf("case %d: empty text", line)
		}
		perItem[cs.Item]++
		if cs.Item == "" {
			if len(cs.Fields) != 0 {
				t.Errorf("case %d: a none case lists fields", line)
			}
			continue
		}
		it, ok := c.Item(cs.Item)
		if !ok {
			t.Errorf("case %d: unknown item %q", line, cs.Item)
			continue
		}
		if _, ok := cs.Fields[it.FreeTextField]; it.FreeTextField != "" && ok {
			t.Errorf("case %d: lists the free-text field %q", line, it.FreeTextField)
		}
		if errs := it.ValidatePartial(it.Normalize(cs.Fields)); len(errs) != 0 {
			t.Errorf("case %d: expected fields invalid: %v", line, errs)
		}
	}
	if perItem[""] != 2 {
		t.Errorf("%d none cases, want 2", perItem[""])
	}
	for _, it := range c.Items {
		if perItem[it.ID] != 7 {
			t.Errorf("%d cases for %s, want 7", perItem[it.ID], it.ID)
		}
	}
	// Paraphrases: a real request in which the offline matcher finds no keyword.
	o := NewOffline(c)
	paraphrases := 0
	for _, cs := range cases {
		if cs.Item != "" && o.Suggest(context.Background(), cs.Text).CatalogItemID == "" {
			paraphrases++
		}
	}
	if paraphrases < 6 {
		t.Errorf("%d paraphrase cases, want at least 6", paraphrases)
	}
}

func TestOfflineEvalAboveThreshold(t *testing.T) {
	c, err := catalog.Load("../../catalog/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	cases, err := LoadCases(repoCases)
	if err != nil {
		t.Fatal(err)
	}
	r := Evaluate(context.Background(), NewOffline(c), c, cases)
	t.Logf("offline eval: items %d/%d (%.4f), fields %d/%d (%.4f)",
		r.ItemCorrect, r.Total, r.ItemAccuracy, r.FieldCorrect, r.FieldTotal, r.FieldAccuracy)
	for _, m := range r.Misses {
		t.Logf("miss: want %q got %q wrong %v: %s", m.WantItem, m.GotItem, m.WrongFields, m.Text)
	}
	if r.ItemAccuracy < offlineItemAccuracyFloor {
		t.Fatalf("item accuracy %.4f is below the floor %.2f", r.ItemAccuracy, offlineItemAccuracyFloor)
	}
}
