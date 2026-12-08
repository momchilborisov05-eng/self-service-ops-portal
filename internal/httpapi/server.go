// Package httpapi is the JSON HTTP API of the portal over requests.Service.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/auth"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/catalog"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/suggest"
)

// TokenVerifier checks a bearer token and returns who sent it. Every error
// for a bad token must wrap auth.ErrInvalidToken; any other error is treated
// as a server failure.
type TokenVerifier interface {
	Verify(ctx context.Context, raw string) (auth.Principal, error)
}

var _ TokenVerifier = (*auth.Verifier)(nil)

// Options are the dependencies of the API. Service, Catalog, Verifier and
// Suggester are required. A nil Log discards logs; a nil Ready means the
// server is always ready.
type Options struct {
	Service   *requests.Service
	Catalog   *catalog.Catalog
	Verifier  TokenVerifier
	Suggester suggest.Suggester
	Log       *slog.Logger
	Ready     func(ctx context.Context) error
}

// RouteInfo describes one route: its method, its stdlib mux path and whether
// it needs a bearer token.
type RouteInfo struct {
	Method, Path string
	Auth         bool
}

type route struct {
	RouteInfo
	handle func(*api, http.ResponseWriter, *http.Request)
}

var routes = []route{
	{RouteInfo{"GET", "/healthz", false}, (*api).healthz},
	{RouteInfo{"GET", "/readyz", false}, (*api).readyz},
	{RouteInfo{"GET", "/api/catalog", true}, (*api).catalog},
	{RouteInfo{"POST", "/api/suggest", true}, (*api).suggest},
	{RouteInfo{"POST", "/api/requests", true}, (*api).createRequest},
	{RouteInfo{"GET", "/api/requests", true}, (*api).listRequests},
	{RouteInfo{"GET", "/api/requests/{id}", true}, (*api).getRequest},
	{RouteInfo{"GET", "/api/approvals", true}, (*api).approvals},
	{RouteInfo{"POST", "/api/requests/{id}/approve", true}, (*api).approve},
	{RouteInfo{"POST", "/api/requests/{id}/reject", true}, (*api).reject},
	{RouteInfo{"POST", "/api/requests/{id}/cancel", true}, (*api).cancel},
	{RouteInfo{"GET", "/api/audit", true}, (*api).audit},
}

// Routes lists every route the server answers.
func Routes() []RouteInfo {
	out := make([]RouteInfo, len(routes))
	for i, rt := range routes {
		out[i] = rt.RouteInfo
	}
	return out
}

// api holds the dependencies the handlers use.
type api struct {
	svc       *requests.Service
	cat       *catalog.Catalog
	verifier  TokenVerifier
	suggester suggest.Suggester
	log       *slog.Logger
	ready     func(ctx context.Context) error
}

// New builds the API handler. It panics when a required dependency is nil.
func New(o Options) http.Handler {
	switch {
	case o.Service == nil:
		panic("httpapi: Options.Service is nil")
	case o.Catalog == nil:
		panic("httpapi: Options.Catalog is nil")
	case o.Verifier == nil:
		panic("httpapi: Options.Verifier is nil")
	case o.Suggester == nil:
		panic("httpapi: Options.Suggester is nil")
	}
	a := &api{
		svc: o.Service, cat: o.Catalog, verifier: o.Verifier, suggester: o.Suggester,
		log: o.Log, ready: o.Ready,
	}
	if a.log == nil {
		a.log = slog.New(slog.DiscardHandler)
	}

	mux := http.NewServeMux()
	methods := map[string][]string{}
	for _, rt := range routes {
		handle := rt.handle
		var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handle(a, w, r) })
		h = limitBody(h)
		if rt.Auth {
			h = a.authenticate(h)
		}
		mux.Handle(rt.Method+" "+rt.Path, h)
		methods[rt.Path] = append(methods[rt.Path], rt.Method)
	}
	// A method-less pattern per known path catches the methods it lacks; the
	// method patterns above are more specific and win.
	for path, ms := range methods {
		slices.Sort(ms)
		allow := strings.Join(slices.Compact(ms), ", ")
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Allow", allow)
			writeError(w, http.StatusMethodNotAllowed, codeMethodNotAllowed, nil)
		})
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, codeNotFound, nil)
	})

	return a.recoverPanics(withRequestID(a.accessLog(securityHeaders(mux))))
}
