package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

const (
	defaultDiscoveryWait = 30 * time.Second
	discoveryInterval    = 500 * time.Millisecond
)

// ErrInvalidToken is wrapped by every error Verify returns. The message of such
// an error never contains the token or any part of it.
var ErrInvalidToken = errors.New("invalid token")

// Config tells a Verifier which issuer and audience to accept.
type Config struct {
	Issuer, Audience string
	// AudienceClaim is "aud" (the default) or "client_id" (Cognito access
	// tokens, which carry the app client in client_id instead of aud).
	AudienceClaim string
	// GroupsClaim is "groups" (the default) or "cognito:groups".
	GroupsClaim string
	// HTTPClient is used for discovery and for fetching the signing keys.
	// Nil means http.DefaultClient.
	HTTPClient *http.Client
	// Now is the clock used for expiry checks. Nil means time.Now.
	Now func() time.Time
	// DiscoveryWait is how long NewVerifier keeps retrying discovery, every
	// 500ms, before it gives up. Zero means 30s.
	DiscoveryWait time.Duration
}

// Verifier checks OIDC access tokens against one issuer. It holds no mutable
// state of its own, so it is safe for concurrent use.
type Verifier struct {
	tokens        *oidc.IDTokenVerifier
	audience      string
	audienceClaim string
	groupsClaim   string
	devIssuer     bool
}

// NewVerifier fetches the issuer's discovery document, retrying until it
// answers, ctx is cancelled or cfg.DiscoveryWait has passed. ctx bounds
// discovery only: once NewVerifier has returned, cancelling it does not affect
// Verify (the signing keys are fetched on first use, with the HTTP client from
// cfg). Discovery errors are not ErrInvalidToken.
func NewVerifier(ctx context.Context, cfg Config) (*Verifier, error) {
	if cfg.Issuer == "" {
		return nil, errors.New("auth: Issuer is required")
	}
	if cfg.Audience == "" {
		return nil, errors.New("auth: Audience is required")
	}
	switch cfg.AudienceClaim {
	case "":
		cfg.AudienceClaim = "aud"
	case "aud", "client_id":
	default:
		return nil, fmt.Errorf("auth: AudienceClaim must be %q or %q, got %q", "aud", "client_id", cfg.AudienceClaim)
	}
	if cfg.GroupsClaim == "" {
		cfg.GroupsClaim = "groups"
	}

	provider, err := discover(ctx, cfg)
	if err != nil {
		return nil, err
	}
	var meta struct {
		DevIssuer bool `json:"dev_issuer"`
	}
	if err := provider.Claims(&meta); err != nil {
		meta.DevIssuer = false
	}

	return &Verifier{
		tokens: provider.Verifier(&oidc.Config{
			ClientID:             cfg.Audience,
			SkipClientIDCheck:    cfg.AudienceClaim == "client_id",
			SupportedSigningAlgs: []string{oidc.RS256},
			Now:                  cfg.Now,
		}),
		audience:      cfg.Audience,
		audienceClaim: cfg.AudienceClaim,
		groupsClaim:   cfg.GroupsClaim,
		devIssuer:     meta.DevIssuer,
	}, nil
}

// discover retries oidc.NewProvider until it succeeds or the time is up. A
// discovery document that names a different issuer is a configuration error
// and is returned at once.
func discover(ctx context.Context, cfg Config) (*oidc.Provider, error) {
	wait := cfg.DiscoveryWait
	if wait <= 0 {
		wait = defaultDiscoveryWait
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	if cfg.HTTPClient != nil {
		ctx = oidc.ClientContext(ctx, cfg.HTTPClient)
	}

	for {
		provider, err := oidc.NewProvider(ctx, cfg.Issuer)
		if err == nil {
			return provider, nil
		}
		var mismatch *oidc.IssuerMismatchError
		if errors.As(err, &mismatch) {
			return nil, fmt.Errorf("auth: discovery at %s: %w", cfg.Issuer, err)
		}
		timer := time.NewTimer(discoveryInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("auth: discovery at %s gave up (%w); last error: %v", cfg.Issuer, ctx.Err(), err)
		case <-timer.C:
		}
	}
}

// DevIssuer reports whether the discovery document says "dev_issuer": true,
// that is, the issuer is the local development one.
func (v *Verifier) DevIssuer() bool { return v.devIssuer }

// Verify checks the token's signature (RS256 only), issuer, audience and
// expiry and returns the principal it describes. Every failure wraps
// ErrInvalidToken.
func (v *Verifier) Verify(ctx context.Context, raw string) (Principal, error) {
	if raw == "" {
		return Principal{}, fmt.Errorf("%w: empty token", ErrInvalidToken)
	}
	tok, err := v.tokens.Verify(ctx, raw)
	if err != nil {
		// The library's messages can quote parts of the token, so only a
		// fixed description goes into our error.
		var expired *oidc.TokenExpiredError
		if errors.As(err, &expired) {
			return Principal{}, fmt.Errorf("%w: token expired", ErrInvalidToken)
		}
		return Principal{}, fmt.Errorf("%w: token verification failed", ErrInvalidToken)
	}
	var claims map[string]any
	if err := tok.Claims(&claims); err != nil {
		return Principal{}, fmt.Errorf("%w: claims unreadable", ErrInvalidToken)
	}
	if v.audienceClaim == "client_id" {
		if id, _ := claims["client_id"].(string); id != v.audience {
			return Principal{}, fmt.Errorf("%w: wrong audience", ErrInvalidToken)
		}
	}
	if tok.Subject == "" {
		return Principal{}, fmt.Errorf("%w: no subject", ErrInvalidToken)
	}

	return Principal{
		Subject: tok.Subject,
		Name:    displayName(claims, tok.Subject),
		Email:   stringClaim(claims, "email"),
		Groups:  groupsClaim(claims, v.groupsClaim),
	}, nil
}

func stringClaim(claims map[string]any, name string) string {
	s, _ := claims[name].(string)
	return s
}

// displayName is the first non-empty of name, preferred_username, username,
// email, and finally the subject.
func displayName(claims map[string]any, subject string) string {
	for _, k := range []string{"name", "preferred_username", "username", "email"} {
		if s := stringClaim(claims, k); s != "" {
			return s
		}
	}
	return subject
}

// groupsClaim reads an array of strings. Anything else (missing, not an
// array, empty, or an array with a non-string element) gives no groups, so a
// malformed claim never grants one.
func groupsClaim(claims map[string]any, name string) []string {
	arr, ok := claims[name].([]any)
	if !ok || len(arr) == 0 {
		return nil
	}
	groups := make([]string, 0, len(arr))
	for _, e := range arr {
		s, ok := e.(string)
		if !ok {
			return nil
		}
		groups = append(groups, s)
	}
	return groups
}
