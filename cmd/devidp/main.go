// Command devidp serves the development token issuer on loopback, with the
// demo users alice, bob and carol. For local development only.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/devidp"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/devstack"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

// run returns 0 after a clean stop by signal, 1 on a start or serve error and
// 2 on a flag error.
func run(args []string) int {
	fs := flag.NewFlagSet("devidp", flag.ContinueOnError)
	addr := fs.String("addr", ":9000", "listen address; without a host it binds 127.0.0.1")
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
	issuer := devstack.LocalURL(ln)
	idp, err := devidp.New(issuer, devstack.Audience, devidp.DemoUsers())
	if err != nil {
		ln.Close()
		log.Error("start", "err", err.Error())
		return 1
	}
	log.Info("listening", "addr", ln.Addr().String(), "issuer", issuer)
	if err := devstack.Serve(ctx, ln, idp, log); err != nil {
		log.Error("serve", "err", err.Error())
		return 1
	}
	return 0
}
