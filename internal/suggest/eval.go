package suggest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
)

// Case is one labeled example: a text, the catalog item it should map to ("" for
// a text that matches no item) and the field values the text states. Fields
// never lists the item's free-text field.
type Case struct {
	Text   string         `json:"text"`
	Item   string         `json:"item"`
	Fields map[string]any `json:"fields"`
}

// Miss is a case the suggester got wrong: the wrong item, or at least one wrong
// expected field. WrongFields is sorted by name.
type Miss struct {
	Text, WantItem, GotItem string
	WrongFields             []string
}

// Report is the outcome of Evaluate. FieldTotal counts the expected fields of
// every case. ItemAccuracy and FieldAccuracy are 0 when their total is 0.
type Report struct {
	Total, ItemCorrect, FieldTotal, FieldCorrect int
	ItemAccuracy, FieldAccuracy                  float64
	Misses                                       []Miss // in case order
}

// LoadCases reads a JSON Lines file. Blank lines are skipped; a line that is
// not a valid case is an error that names the line number.
func LoadCases(path string) ([]Case, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("suggest: %w", err)
	}
	var cases []Case
	for i, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(line))
		dec.DisallowUnknownFields()
		var cs Case
		if err := dec.Decode(&cs); err != nil {
			return nil, fmt.Errorf("suggest: %s line %d: %w", path, i+1, err)
		}
		if dec.More() {
			return nil, fmt.Errorf("suggest: %s line %d: more than one JSON value", path, i+1)
		}
		cases = append(cases, cs)
	}
	return cases, nil
}

// Evaluate runs s over the cases. The item is correct when the ids are equal.
// Every expected field counts. When the item is wrong, all of the case's
// fields are wrong, because the form the user would get is for another item.
// Otherwise a field is correct when the normalized expected and suggested
// values print the same.
func Evaluate(ctx context.Context, s Suggester, c *catalog.Catalog, cases []Case) Report {
	r := Report{Misses: []Miss{}}
	for _, cs := range cases {
		got := s.Suggest(ctx, cs.Text)
		r.Total++
		itemOK := got.CatalogItemID == cs.Item
		if itemOK {
			r.ItemCorrect++
		}

		want, have := cs.Fields, got.Fields
		if it, ok := c.Item(cs.Item); ok {
			want, have = it.Normalize(cs.Fields), it.Normalize(got.Fields)
		}
		var wrong []string
		for name, w := range want {
			r.FieldTotal++
			h, present := have[name]
			if itemOK && present && fmt.Sprint(w) == fmt.Sprint(h) {
				r.FieldCorrect++
			} else {
				wrong = append(wrong, name)
			}
		}
		sort.Strings(wrong)
		if !itemOK || len(wrong) > 0 {
			r.Misses = append(r.Misses, Miss{Text: cs.Text, WantItem: cs.Item, GotItem: got.CatalogItemID, WrongFields: wrong})
		}
	}
	if r.Total > 0 {
		r.ItemAccuracy = float64(r.ItemCorrect) / float64(r.Total)
	}
	if r.FieldTotal > 0 {
		r.FieldAccuracy = float64(r.FieldCorrect) / float64(r.FieldTotal)
	}
	return r
}
