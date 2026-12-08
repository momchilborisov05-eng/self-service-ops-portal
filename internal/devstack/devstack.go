// Package devstack runs the whole portal on one machine for development: the
// dev token issuer, the Jira and Rundeck fakes and the API, all on loopback.
// It never reads the environment.
package devstack

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/app"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/auth"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/config"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/devidp"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/jira/jirafake"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/rundeck/rundeckfake"
)

// Fixed values of the dev stack.
const (
	Audience          = "ops-portal"
	JiraEmail         = "bot@northwind.example"
	JiraToken         = "dev-jira-token"
	JiraServiceDeskID = "1"
	RundeckToken      = "dev-rundeck-token"
	RundeckAPIVersion = 60

	DefaultCatalogPath  = "catalog/catalog.json"
	DefaultPollInterval = 2 * time.Second

	shutdownTimeout = 10 * time.Second
)

// Options configure Start. An empty address means 127.0.0.1:0; an address
// without a host binds 127.0.0.1. PollInterval of zero or less means
// DefaultPollInterval; an empty CatalogPath means DefaultCatalogPath; a nil
// Log discards; an empty AnthropicAPIKey means the offline suggester.
type Options struct {
	IDPAddr, JiraAddr, RundeckAddr, APIAddr string
	PollInterval                            time.Duration
	Seed                                    bool
	Log                                     *slog.Logger
	CatalogPath                             string
	AnthropicAPIKey                         string
}

// Stack is a running dev stack. Its URLs are http://localhost:<port>.
type Stack struct {
	IDPURL, JiraURL, RundeckURL, APIURL string
	IDP                                 *devidp.IDP
	Jira                                *jirafake.Fake
	Rundeck                             *rundeckfake.Fake
	Service                             *requests.Service

	wg sync.WaitGroup
}

// Wait blocks until every server and the poller have stopped, which happens
// after the ctx given to Start is done.
func (s *Stack) Wait() { s.wg.Wait() }

// Start opens the four listeners, serves the issuer and the fakes, wires the
// API with app.New, seeds demo requests when asked, then serves the API and
// runs the poller until ctx is done. On error everything started is stopped
// before Start returns.
func Start(ctx context.Context, o Options) (_ *Stack, err error) {
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if o.PollInterval <= 0 {
		o.PollInterval = DefaultPollInterval
	}
	if o.CatalogPath == "" {
		o.CatalogPath = DefaultCatalogPath
	}

	addrs := []string{o.IDPAddr, o.JiraAddr, o.RundeckAddr, o.APIAddr}
	lns := make([]net.Listener, 0, len(addrs))
	for _, a := range addrs {
		ln, lerr := Listen(a)
		if lerr != nil {
			for _, open := range lns {
				open.Close()
			}
			return nil, fmt.Errorf("devstack: listen on %s: %w", loopbackAddr(a), lerr)
		}
		lns = append(lns, ln)
	}

	ctx, stop := context.WithCancel(ctx)
	st := &Stack{
		IDPURL:     LocalURL(lns[0]),
		JiraURL:    LocalURL(lns[1]),
		RundeckURL: LocalURL(lns[2]),
		APIURL:     LocalURL(lns[3]),
	}
	serve := func(ln net.Listener, h http.Handler) {
		st.wg.Add(1)
		go func() {
			defer st.wg.Done()
			if serr := Serve(ctx, ln, h, log); serr != nil {
				log.Error("devstack: serve", "addr", ln.Addr().String(), "err", serr.Error())
			}
		}()
	}
	served := 0
	defer func() {
		if err != nil {
			stop()
			for _, ln := range lns[served:] {
				ln.Close()
			}
			st.wg.Wait()
		}
	}()

	st.IDP, err = devidp.New(st.IDPURL, Audience, devidp.DemoUsers())
	if err != nil {
		return nil, fmt.Errorf("devstack: dev issuer: %w", err)
	}
	st.Jira = jirafake.New(JiraEmail, JiraToken)
	st.Rundeck = rundeckfake.New(RundeckToken, RundeckAPIVersion)
	serve(lns[0], st.IDP)
	serve(lns[1], st.Jira)
	serve(lns[2], st.Rundeck)
	served = 3

	cfg := config.Config{
		AppEnv:            config.EnvDevelopment,
		Addr:              lns[3].Addr().String(),
		CatalogPath:       o.CatalogPath,
		OIDCIssuer:        st.IDPURL,
		OIDCAudience:      Audience,
		OIDCAudienceClaim: "aud",
		OIDCGroupsClaim:   "groups",
		JiraBaseURL:       st.JiraURL,
		JiraEmail:         JiraEmail,
		JiraAPIToken:      JiraToken,
		JiraServiceDeskID: JiraServiceDeskID,
		RundeckBaseURL:    st.RundeckURL,
		RundeckToken:      RundeckToken,
		RundeckAPIVersion: RundeckAPIVersion,
		AnthropicAPIKey:   o.AnthropicAPIKey,
		PollerEnabled:     true,
		PollInterval:      o.PollInterval,
		RunTimeout:        time.Hour,
		StartTimeout:      2 * time.Minute,
		LogLevel:          slog.LevelInfo,
	}
	a, err := app.New(ctx, cfg, log, nil)
	if err != nil {
		return nil, fmt.Errorf("devstack: %w", err)
	}
	st.Service = a.Service

	if o.Seed {
		if err = seed(ctx, a.Service); err != nil {
			return nil, fmt.Errorf("devstack: seed: %w", err)
		}
	}

	serve(lns[3], a.Handler)
	served = 4
	st.wg.Add(1)
	go func() {
		defer st.wg.Done()
		a.Poller.Run(ctx)
	}()
	// Release the derived context once the caller's ends, so stop is always
	// called.
	st.wg.Add(1)
	go func() {
		defer st.wg.Done()
		<-ctx.Done()
		stop()
	}()
	return st, nil
}

// seed submits the demo requests through the service, as the demo users.
func seed(ctx context.Context, svc *requests.Service) error {
	users := devidp.DemoUsers()
	principal := func(i int) auth.Principal {
		u := users[i]
		return auth.Principal{Subject: u.Subject, Name: u.Name, Email: u.Email, Groups: u.Groups}
	}
	alice, bob := principal(0), principal(1)

	submit := func(item string, fields map[string]any) (requests.Request, error) {
		r, _, err := svc.Submit(ctx, alice, item, fields, "")
		if err != nil {
			return r, fmt.Errorf("submit %s: %w", item, err)
		}
		return r, nil
	}

	if _, err := submit("restart-service", map[string]any{
		"service": "checkout-api", "environment": "production", "reason": "Memory leak after the last deploy",
	}); err != nil {
		return err
	}
	if _, err := submit("access-request", map[string]any{
		"application": "billing-db", "role": "read", "justification": "Quarterly invoice reconciliation", "duration_days": 30,
	}); err != nil {
		return err
	}
	if _, err := submit("restart-service", map[string]any{
		"service": "search-indexer", "environment": "staging", "reason": "Reindex after schema change",
	}); err != nil {
		return err
	}
	devEnv, err := submit("dev-environment", map[string]any{"name": "feature-login", "ttl_hours": 48, "size": "M"})
	if err != nil {
		return err
	}
	if _, err := svc.Reject(ctx, bob, devEnv.ID, "Please use 24 hours"); err != nil {
		return fmt.Errorf("reject dev-environment: %w", err)
	}
	rotate, err := submit("rotate-secret", map[string]any{"service": "notifications", "environment": "staging"})
	if err != nil {
		return err
	}
	if _, err := svc.Cancel(ctx, alice, rotate.ID, "No longer needed"); err != nil {
		return fmt.Errorf("cancel rotate-secret: %w", err)
	}
	return nil
}

// Listen opens a TCP listener on loopbackAddr(addr).
func Listen(addr string) (net.Listener, error) {
	return net.Listen("tcp", loopbackAddr(addr))
}

// loopbackAddr gives an address without a host the host 127.0.0.1. An empty
// address means 127.0.0.1:0. An explicit host, or an address that does not
// split, is returned as given.
func loopbackAddr(addr string) string {
	if addr == "" {
		return "127.0.0.1:0"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host != "" {
		return addr
	}
	return net.JoinHostPort("127.0.0.1", port)
}

// LocalURL is http://localhost:<port> for a TCP listener.
func LocalURL(ln net.Listener) string {
	return "http://localhost:" + strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
}

// Serve serves h on ln until ctx is done, then shuts the server down within
// 10 s. It returns nil after a clean stop and the error when serving fails.
func Serve(ctx context.Context, ln net.Listener, h http.Handler, log *slog.Logger) error {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	select {
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		srv.Close()
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
