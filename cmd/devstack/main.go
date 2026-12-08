// Command devstack runs the whole portal on loopback for local development:
// the dev token issuer on :9000, the Jira fake on :9100, the Rundeck fake on
// :9200 and the API on :8080. It reads ANTHROPIC_API_KEY; without it the
// suggester runs offline.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/devidp"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/devstack"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Getenv))
}

// run returns 0 after a clean stop by signal, 1 on a start error and 2 on a
// flag error.
func run(args []string, stdout io.Writer, getenv func(string) string) int {
	fs := flag.NewFlagSet("devstack", flag.ContinueOnError)
	seed := fs.Bool("seed", true, "submit the demo requests at start")
	catalogPath := fs.String("catalog", devstack.DefaultCatalogPath, "catalog file")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	key := strings.TrimSpace(getenv("ANTHROPIC_API_KEY"))
	st, err := devstack.Start(ctx, devstack.Options{
		IDPAddr: ":9000", JiraAddr: ":9100", RundeckAddr: ":9200", APIAddr: ":8080",
		Seed: *seed, Log: log, CatalogPath: *catalogPath, AnthropicAPIKey: key,
	})
	if err != nil {
		log.Error("start", "err", err.Error())
		return 1
	}
	mode := "offline"
	if key != "" {
		mode = "claude"
	}
	banner(stdout, st, mode, *seed)
	st.Wait()
	return 0
}

// banner prints where everything runs. It never prints a token or a key.
func banner(w io.Writer, st *devstack.Stack, mode string, seeded bool) {
	fmt.Fprintln(w, "Ops Portal dev stack (local development only)")
	fmt.Fprintf(w, "  API          %s\n", st.APIURL)
	fmt.Fprintf(w, "  Token issuer %s\n", st.IDPURL)
	fmt.Fprintf(w, "  Jira fake    %s\n", st.JiraURL)
	fmt.Fprintf(w, "  Rundeck fake %s\n", st.RundeckURL)
	fmt.Fprintf(w, "  Suggester    %s\n", mode)
	fmt.Fprintf(w, "  Demo data    %v\n", seeded)
	fmt.Fprintln(w, "Demo users (POST username=<name> to the issuer's /token):")
	for _, u := range devidp.DemoUsers() {
		groups := strings.Join(u.Groups, ", ")
		if groups == "" {
			groups = "no groups"
		}
		fmt.Fprintf(w, "  %-6s %-16s %s\n", u.Username, u.Name, groups)
	}
	fmt.Fprintln(w, "Press Ctrl+C to stop.")
}
