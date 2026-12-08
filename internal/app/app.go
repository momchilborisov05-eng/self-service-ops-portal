// Package app wires the API together from a Config: catalog, store, Jira,
// Rundeck, token verifier, suggester, request service, HTTP handler and
// poller.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/auth"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/config"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/httpapi"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/httpx"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/jira"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/rundeck"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/store/memstore"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/suggest"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/worker"
)

// ErrDevIssuerInProduction is returned by New when APP_ENV is production and
// the token issuer is the local development issuer.
var ErrDevIssuerInProduction = errors.New("the development token issuer is not allowed in production")

// DefaultHTTPTimeout bounds each outbound call when New gets no client.
const DefaultHTTPTimeout = 15 * time.Second

// Retry is the retry policy for Jira and Rundeck calls.
var Retry = httpx.Retry{Attempts: 3, BaseDelay: 200 * time.Millisecond, MaxDelay: 5 * time.Second}

// App is the wired API.
type App struct {
	Handler http.Handler
	Service *requests.Service
	Poller  *worker.Poller
	Config  config.Config
}

// New builds the App. ctx bounds the token issuer's discovery only. A nil log
// discards; a nil hc means one client with DefaultHTTPTimeout, shared by Jira,
// Rundeck and the verifier. The Poller is always built; the caller decides
// whether to run it. Errors start with "app: <step>: ".
func New(ctx context.Context, cfg config.Config, log *slog.Logger, hc *http.Client) (*App, error) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if hc == nil {
		hc = &http.Client{Timeout: DefaultHTTPTimeout}
	}

	cat, err := catalog.Load(cfg.CatalogPath)
	if err != nil {
		return nil, fmt.Errorf("app: load catalog: %w", err)
	}
	tickets, err := jira.New(jira.Config{
		BaseURL: cfg.JiraBaseURL, Email: cfg.JiraEmail, APIToken: cfg.JiraAPIToken,
		ServiceDeskID: cfg.JiraServiceDeskID, HTTPClient: hc, Retry: Retry,
	})
	if err != nil {
		return nil, fmt.Errorf("app: jira client: %w", err)
	}
	runner, err := rundeck.New(rundeck.Config{
		BaseURL: cfg.RundeckBaseURL, Token: cfg.RundeckToken, APIVersion: cfg.RundeckAPIVersion,
		HTTPClient: hc, Retry: Retry,
	})
	if err != nil {
		return nil, fmt.Errorf("app: rundeck client: %w", err)
	}
	svc, err := requests.NewService(requests.Deps{
		Store: memstore.New(time.Now), Catalog: cat, Tickets: tickets, Runner: runner, Log: log,
		StartTimeout: cfg.StartTimeout, RunTimeout: cfg.RunTimeout,
	})
	if err != nil {
		return nil, fmt.Errorf("app: request service: %w", err)
	}
	verifier, err := auth.NewVerifier(ctx, auth.Config{
		Issuer: cfg.OIDCIssuer, Audience: cfg.OIDCAudience,
		AudienceClaim: cfg.OIDCAudienceClaim, GroupsClaim: cfg.OIDCGroupsClaim,
		HTTPClient: hc,
	})
	if err != nil {
		return nil, fmt.Errorf("app: verifier: %w", err)
	}
	if cfg.AppEnv == config.EnvProduction && verifier.DevIssuer() {
		return nil, fmt.Errorf("app: verifier: %w", ErrDevIssuerInProduction)
	}

	var suggester suggest.Suggester
	mode := suggest.SourceOffline
	if cfg.AnthropicAPIKey != "" {
		suggester = suggest.NewClaude(cat, cfg.AnthropicAPIKey, suggest.NewOffline(cat)).WithLogger(log)
		mode = suggest.SourceClaude
	} else {
		suggester = suggest.NewOffline(cat)
	}

	handler := httpapi.New(httpapi.Options{
		Service: svc, Catalog: cat, Verifier: verifier, Suggester: suggester, Log: log,
		Ready: func(context.Context) error { return nil },
	})
	log.Info("app ready", "suggester", mode, "devIssuer", verifier.DevIssuer(), "store", "memory")
	return &App{
		Handler: handler,
		Service: svc,
		Poller:  worker.New(svc, cfg.PollInterval, log),
		Config:  cfg,
	}, nil
}
