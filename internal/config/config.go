// Package config reads the API's configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Config is the API's configuration. Build it with FromEnv.
type Config struct {
	AppEnv, Addr, CatalogPath                                    string
	OIDCIssuer, OIDCAudience, OIDCAudienceClaim, OIDCGroupsClaim string
	JiraBaseURL, JiraEmail, JiraAPIToken, JiraServiceDeskID      string
	RundeckBaseURL, RundeckToken                                 string
	RundeckAPIVersion                                            int
	AnthropicAPIKey                                              string
	PollerEnabled                                                bool
	PollInterval, RunTimeout, StartTimeout                       time.Duration
	LogLevel                                                     slog.Level
}

// Values of AppEnv.
const (
	EnvDevelopment = "development"
	EnvProduction  = "production"
)

// requiredVars are the variables that must be set, in the order an error
// lists them.
var requiredVars = []string{
	"OIDC_ISSUER", "OIDC_AUDIENCE", "JIRA_BASE_URL", "JIRA_EMAIL", "JIRA_API_TOKEN",
	"JIRA_SERVICE_DESK_ID", "RUNDECK_BASE_URL", "RUNDECK_API_TOKEN",
}

// FromEnv reads the configuration through getenv. Every value is trimmed; a
// required variable that is empty counts as missing. All problems go into one
// error: the missing names first, then each bad value with its variable name.
// The error never quotes a secret or a URL. On error the Config is zero.
func FromEnv(getenv func(string) string) (Config, error) {
	get := func(name string) string { return strings.TrimSpace(getenv(name)) }
	or := func(name, def string) string {
		if v := get(name); v != "" {
			return v
		}
		return def
	}

	var missing, bad []string
	for _, name := range requiredVars {
		if get(name) == "" {
			missing = append(missing, name)
		}
	}

	c := Config{
		AppEnv:            or("APP_ENV", EnvDevelopment),
		Addr:              or("ADDR", ":8080"),
		CatalogPath:       or("CATALOG_PATH", "catalog/catalog.json"),
		OIDCIssuer:        get("OIDC_ISSUER"),
		OIDCAudience:      get("OIDC_AUDIENCE"),
		OIDCAudienceClaim: or("OIDC_AUDIENCE_CLAIM", "aud"),
		OIDCGroupsClaim:   or("OIDC_GROUPS_CLAIM", "groups"),
		JiraBaseURL:       get("JIRA_BASE_URL"),
		JiraEmail:         get("JIRA_EMAIL"),
		JiraAPIToken:      get("JIRA_API_TOKEN"),
		JiraServiceDeskID: get("JIRA_SERVICE_DESK_ID"),
		RundeckBaseURL:    get("RUNDECK_BASE_URL"),
		RundeckToken:      get("RUNDECK_API_TOKEN"),
		AnthropicAPIKey:   get("ANTHROPIC_API_KEY"),
	}

	if c.AppEnv != EnvDevelopment && c.AppEnv != EnvProduction {
		bad = append(bad, fmt.Sprintf("APP_ENV: must be %q or %q, got %q", EnvDevelopment, EnvProduction, c.AppEnv))
	}
	for _, u := range []struct{ name, value string }{
		{"OIDC_ISSUER", c.OIDCIssuer}, {"JIRA_BASE_URL", c.JiraBaseURL}, {"RUNDECK_BASE_URL", c.RundeckBaseURL},
	} {
		if u.value != "" && !validURL(u.value) {
			bad = append(bad, u.name+": must be an absolute http or https URL with a host and no user info")
		}
	}

	version := or("RUNDECK_API_VERSION", "60")
	if n, err := strconv.Atoi(version); err != nil || n < 1 {
		bad = append(bad, fmt.Sprintf("RUNDECK_API_VERSION: must be a whole number of at least 1, got %q", version))
	} else {
		c.RundeckAPIVersion = n
	}

	enabled := or("POLLER_ENABLED", "false")
	if b, err := strconv.ParseBool(enabled); err != nil {
		bad = append(bad, fmt.Sprintf("POLLER_ENABLED: must be true or false, got %q", enabled))
	} else {
		c.PollerEnabled = b
	}

	for _, d := range []struct {
		name, def string
		dst       *time.Duration
	}{
		{"POLL_INTERVAL", "5s", &c.PollInterval},
		{"RUN_TIMEOUT", "1h", &c.RunTimeout},
		{"START_TIMEOUT", "2m", &c.StartTimeout},
	} {
		v := or(d.name, d.def)
		if parsed, err := time.ParseDuration(v); err != nil || parsed <= 0 {
			bad = append(bad, fmt.Sprintf("%s: must be a duration greater than zero such as 5s or 2m, got %q", d.name, v))
		} else {
			*d.dst = parsed
		}
	}

	level := or("LOG_LEVEL", "info")
	if err := c.LogLevel.UnmarshalText([]byte(level)); err != nil {
		bad = append(bad, fmt.Sprintf("LOG_LEVEL: must be debug, info, warn or error, got %q", level))
	}

	if len(missing) == 0 && len(bad) == 0 {
		return c, nil
	}
	var problems []string
	if len(missing) > 0 {
		problems = append(problems, "missing "+strings.Join(missing, ", "))
	}
	problems = append(problems, bad...)
	return Config{}, errors.New("config: " + strings.Join(problems, "; "))
}

// validURL reports whether s is an absolute http or https URL with a host and
// without user info.
func validURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}

// secret is how a secret appears in logs.
func secret(v string) string {
	if v == "" {
		return "[unset]"
	}
	return "[redacted]"
}

// LogValue logs the configuration as a group keyed by the environment
// variable names. Secrets show as "[redacted]" when set and "[unset]" when
// empty.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("APP_ENV", c.AppEnv),
		slog.String("ADDR", c.Addr),
		slog.String("CATALOG_PATH", c.CatalogPath),
		slog.String("OIDC_ISSUER", c.OIDCIssuer),
		slog.String("OIDC_AUDIENCE", c.OIDCAudience),
		slog.String("OIDC_AUDIENCE_CLAIM", c.OIDCAudienceClaim),
		slog.String("OIDC_GROUPS_CLAIM", c.OIDCGroupsClaim),
		slog.String("JIRA_BASE_URL", c.JiraBaseURL),
		slog.String("JIRA_EMAIL", c.JiraEmail),
		slog.String("JIRA_API_TOKEN", secret(c.JiraAPIToken)),
		slog.String("JIRA_SERVICE_DESK_ID", c.JiraServiceDeskID),
		slog.String("RUNDECK_BASE_URL", c.RundeckBaseURL),
		slog.String("RUNDECK_API_TOKEN", secret(c.RundeckToken)),
		slog.Int("RUNDECK_API_VERSION", c.RundeckAPIVersion),
		slog.String("ANTHROPIC_API_KEY", secret(c.AnthropicAPIKey)),
		slog.Bool("POLLER_ENABLED", c.PollerEnabled),
		slog.String("POLL_INTERVAL", c.PollInterval.String()),
		slog.String("RUN_TIMEOUT", c.RunTimeout.String()),
		slog.String("START_TIMEOUT", c.StartTimeout.String()),
		slog.String("LOG_LEVEL", c.LogLevel.String()),
	)
}
