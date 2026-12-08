// Command fakejira serves the Jira Service Management fake on loopback. It
// accepts basic auth with the dev stack's Jira email and token. For local
// development only.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/devstack"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/jira/jirafake"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

// run returns 0 after a clean stop by signal, 1 on a start or serve error and
// 2 on a flag error.
func run(args []string) int {
	fs := flag.NewFlagSet("fakejira", flag.ContinueOnError)
	addr := fs.String("addr", ":9100", "listen address; without a host it binds 127.0.0.1")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ln, err := devstack.Listen(*addr)
	if err != nil {
		log.Error("listen", "addr", *addr, "err", err.Error())
		return 1
	}
	log.Info("listening", "addr", ln.Addr().String(), "url", devstack.LocalURL(ln))
	if err := devstack.Serve(ctx, ln, jirafake.New(devstack.JiraEmail, devstack.JiraToken), log); err != nil {
		log.Error("serve", "err", err.Error())
		return 1
	}
	return 0
}
