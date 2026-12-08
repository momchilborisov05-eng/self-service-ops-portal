// Command smoke runs the end-to-end smoke test against a running dev stack.
// It gets tokens for alice (requester) and bob (approver) from the dev issuer.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/smoke"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run returns 0 when all scenarios pass, 1 when one fails and 2 on a flag
// error.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("smoke", flag.ContinueOnError)
	fs.SetOutput(stderr)
	api := fs.String("api", "http://localhost:8080", "API base URL")
	jira := fs.String("jira", "http://localhost:9100", "Jira fake base URL")
	idp := fs.String("idp", "http://localhost:9000", "dev token issuer base URL")
	timeout := fs.Duration("timeout", 60*time.Second, "how long each wait may take")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	requester, err := smoke.DevToken(ctx, nil, *idp, "alice")
	if err != nil {
		fmt.Fprintf(stderr, "smoke: %v\n", err)
		return 1
	}
	approver, err := smoke.DevToken(ctx, nil, *idp, "bob")
	if err != nil {
		fmt.Fprintf(stderr, "smoke: %v\n", err)
		return 1
	}
	err = smoke.Run(ctx, smoke.Config{
		APIBase: *api, JiraFakeBase: *jira, RequesterToken: requester, ApproverToken: approver, Timeout: *timeout,
	})
	if err != nil {
		fmt.Fprintf(stderr, "smoke: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, "smoke: 3/3 scenarios passed")
	return 0
}
