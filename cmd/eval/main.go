// Command eval measures a suggester against the labeled cases in
// eval/suggest_cases.jsonl: the offline matcher by default, Claude with -live.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/suggest"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.Getenv))
}

// run returns the exit code: 0 on success, 1 when the catalog or the cases
// cannot be loaded, 2 for a flag error or -live without ANTHROPIC_API_KEY.
func run(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	fs.SetOutput(stderr)
	casesPath := fs.String("cases", "eval/suggest_cases.jsonl", "labeled cases (JSON Lines)")
	catalogPath := fs.String("catalog", "catalog/catalog.json", "catalog file")
	live := fs.Bool("live", false, "ask Claude (needs ANTHROPIC_API_KEY) instead of the offline matcher")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "eval: unexpected argument %q\n", fs.Arg(0))
		return 2
	}

	key := ""
	if *live {
		if key = getenv("ANTHROPIC_API_KEY"); key == "" {
			fmt.Fprintln(stderr, "ANTHROPIC_API_KEY is not set")
			return 2
		}
	}

	cat, err := catalog.Load(*catalogPath)
	if err != nil {
		fmt.Fprintf(stderr, "eval: %v\n", err)
		return 1
	}
	cases, err := suggest.LoadCases(*casesPath)
	if err != nil {
		fmt.Fprintf(stderr, "eval: %v\n", err)
		return 1
	}

	source := "offline"
	var s suggest.Suggester = suggest.NewOffline(cat)
	var counted *counting
	if *live {
		source = "claude"
		claude := suggest.NewClaude(cat, key, suggest.NewOffline(cat)).
			WithLogger(slog.New(slog.NewTextHandler(stderr, nil)))
		counted = &counting{inner: claude}
		s = counted
	}

	r := suggest.Evaluate(context.Background(), s, cat, cases)

	fmt.Fprintf(stdout, "source: %s\n", source)
	fmt.Fprintf(stdout, "items: %d/%d (%s)\n", r.ItemCorrect, r.Total, percent(r.ItemCorrect, r.Total))
	fmt.Fprintf(stdout, "fields: %d/%d (%s)\n", r.FieldCorrect, r.FieldTotal, percent(r.FieldCorrect, r.FieldTotal))
	if counted != nil {
		// Claude falls back to the offline matcher on any API problem, so say
		// who answered: the numbers above are Claude's alone only if offline is 0.
		fmt.Fprintf(stdout, "answered by: claude %d, offline %d\n", counted.claude.Load(), counted.offline.Load())
	}
	for _, m := range r.Misses {
		fmt.Fprintf(stdout, "miss: %q | want: %s | got: %s | wrong fields: %s\n",
			m.Text, itemName(m.WantItem), itemName(m.GotItem), fieldList(m.WrongFields))
	}
	return 0
}

// counting counts each answer by its Result.Source.
type counting struct {
	inner           suggest.Suggester
	claude, offline atomic.Int64
}

func (c *counting) Suggest(ctx context.Context, text string) suggest.Result {
	res := c.inner.Suggest(ctx, text)
	switch res.Source {
	case suggest.SourceClaude:
		c.claude.Add(1)
	case suggest.SourceOffline:
		c.offline.Add(1)
	}
	return res
}

func percent(n, total int) string {
	if total == 0 {
		return "0.0%"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(total))
}

func itemName(id string) string {
	if id == "" {
		return "(none)"
	}
	return id
}

func fieldList(names []string) string {
	if len(names) == 0 {
		return "-"
	}
	return strings.Join(names, ", ")
}
