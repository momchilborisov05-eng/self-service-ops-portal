package config

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"
)

const (
	jiraSecret      = "jira-secret-value-123"
	rundeckSecret   = "rundeck-secret-value-456"
	anthropicSecret = "sk-ant-secret-value-789"
)

// requiredNames are the required variables in the order the brief lists them.
var requiredNames = []string{
	"OIDC_ISSUER", "OIDC_AUDIENCE", "JIRA_BASE_URL", "JIRA_EMAIL", "JIRA_API_TOKEN",
	"JIRA_SERVICE_DESK_ID", "RUNDECK_BASE_URL", "RUNDECK_API_TOKEN",
}

// requiredEnv sets every required variable to a valid value.
func requiredEnv() map[string]string {
	return map[string]string{
		"OIDC_ISSUER":          "http://localhost:9000",
		"OIDC_AUDIENCE":        "ops-portal",
		"JIRA_BASE_URL":        "https://northwind.atlassian.net",
		"JIRA_EMAIL":           "bot@northwind.example",
		"JIRA_API_TOKEN":       jiraSecret,
		"JIRA_SERVICE_DESK_ID": "1",
		"RUNDECK_BASE_URL":     "https://rundeck.northwind.example",
		"RUNDECK_API_TOKEN":    rundeckSecret,
	}
}

func getenv(env map[string]string) func(string) string {
	return func(k string) string { return env[k] }
}

func TestFromEnvDefaults(t *testing.T) {
	cfg, err := FromEnv(getenv(requiredEnv()))
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	checks := []struct {
		name      string
		got, want any
	}{
		{"AppEnv", cfg.AppEnv, "development"},
		{"Addr", cfg.Addr, ":8080"},
		{"CatalogPath", cfg.CatalogPath, "catalog/catalog.json"},
		{"OIDCAudienceClaim", cfg.OIDCAudienceClaim, "aud"},
		{"OIDCGroupsClaim", cfg.OIDCGroupsClaim, "groups"},
		{"RundeckAPIVersion", cfg.RundeckAPIVersion, 60},
		{"AnthropicAPIKey", cfg.AnthropicAPIKey, ""},
		{"PollerEnabled", cfg.PollerEnabled, false},
		{"PollInterval", cfg.PollInterval, 5 * time.Second},
		{"RunTimeout", cfg.RunTimeout, time.Hour},
		{"StartTimeout", cfg.StartTimeout, 2 * time.Minute},
		{"LogLevel", cfg.LogLevel, slog.LevelInfo},
		{"OIDCIssuer", cfg.OIDCIssuer, "http://localhost:9000"},
		{"JiraAPIToken", cfg.JiraAPIToken, jiraSecret},
		{"RundeckToken", cfg.RundeckToken, rundeckSecret},
		{"JiraServiceDeskID", cfg.JiraServiceDeskID, "1"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
}

func TestFromEnvReadsEveryValue(t *testing.T) {
	env := requiredEnv()
	env["APP_ENV"] = "production"
	env["ADDR"] = "127.0.0.1:9999"
	env["CATALOG_PATH"] = "/etc/portal/catalog.json"
	env["OIDC_AUDIENCE_CLAIM"] = "client_id"
	env["OIDC_GROUPS_CLAIM"] = "cognito:groups"
	env["RUNDECK_API_VERSION"] = "47"
	env["ANTHROPIC_API_KEY"] = anthropicSecret
	env["POLLER_ENABLED"] = "true"
	env["POLL_INTERVAL"] = "750ms"
	env["RUN_TIMEOUT"] = "90m"
	env["START_TIMEOUT"] = "30s"
	env["LOG_LEVEL"] = "debug"
	cfg, err := FromEnv(getenv(env))
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	want := Config{
		AppEnv: "production", Addr: "127.0.0.1:9999", CatalogPath: "/etc/portal/catalog.json",
		OIDCIssuer: "http://localhost:9000", OIDCAudience: "ops-portal",
		OIDCAudienceClaim: "client_id", OIDCGroupsClaim: "cognito:groups",
		JiraBaseURL: "https://northwind.atlassian.net", JiraEmail: "bot@northwind.example",
		JiraAPIToken: jiraSecret, JiraServiceDeskID: "1",
		RundeckBaseURL: "https://rundeck.northwind.example", RundeckToken: rundeckSecret, RundeckAPIVersion: 47,
		AnthropicAPIKey: anthropicSecret,
		PollerEnabled:   true, PollInterval: 750 * time.Millisecond, RunTimeout: 90 * time.Minute, StartTimeout: 30 * time.Second,
		LogLevel: slog.LevelDebug,
	}
	if cfg != want {
		t.Fatalf("FromEnv =\n%+v\nwant\n%+v", cfg, want)
	}
}

func TestFromEnvMissingRequiredListsAll(t *testing.T) {
	cfg, err := FromEnv(getenv(map[string]string{}))
	if err == nil {
		t.Fatal("FromEnv on an empty env: want an error")
	}
	if cfg != (Config{}) {
		t.Errorf("FromEnv returned %+v with an error, want the zero Config", cfg)
	}
	msg := err.Error()
	last := -1
	for _, name := range requiredNames {
		i := strings.Index(msg, name)
		if i < 0 {
			t.Errorf("error %q does not mention %s", msg, name)
			continue
		}
		if i < last {
			t.Errorf("error %q lists %s out of the brief's order", msg, name)
		}
		last = i
	}
}

func TestFromEnvWhitespaceOnlyCountsAsMissing(t *testing.T) {
	env := requiredEnv()
	env["JIRA_EMAIL"] = "   "
	_, err := FromEnv(getenv(env))
	if err == nil || !strings.Contains(err.Error(), "JIRA_EMAIL") {
		t.Fatalf("err = %v, want one naming JIRA_EMAIL", err)
	}
}

func TestFromEnvTrimsValues(t *testing.T) {
	env := requiredEnv()
	env["OIDC_AUDIENCE"] = "  ops-portal\t"
	env["POLL_INTERVAL"] = " 2s "
	env["POLLER_ENABLED"] = " true\n"
	env["RUNDECK_API_VERSION"] = " 61 "
	env["APP_ENV"] = " production "
	env["ANTHROPIC_API_KEY"] = "  " + anthropicSecret + "  "
	env["OIDC_ISSUER"] = " http://localhost:9000 "
	cfg, err := FromEnv(getenv(env))
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if cfg.OIDCAudience != "ops-portal" || cfg.PollInterval != 2*time.Second || !cfg.PollerEnabled ||
		cfg.RundeckAPIVersion != 61 || cfg.AppEnv != "production" || cfg.AnthropicAPIKey != anthropicSecret ||
		cfg.OIDCIssuer != "http://localhost:9000" {
		t.Fatalf("values not trimmed: %+v", cfg)
	}
}

func TestFromEnvKeepsIssuerAsGiven(t *testing.T) {
	env := requiredEnv()
	env["OIDC_ISSUER"] = "https://idp.northwind.example/realms/ops/"
	cfg, err := FromEnv(getenv(env))
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if cfg.OIDCIssuer != "https://idp.northwind.example/realms/ops/" {
		t.Fatalf("OIDCIssuer = %q, want it unchanged", cfg.OIDCIssuer)
	}
}

func TestFromEnvBadValues(t *testing.T) {
	cases := []struct{ name, value string }{
		{"POLL_INTERVAL", "fast"},
		{"RUNDECK_API_VERSION", "x"},
		{"POLLER_ENABLED", "maybe"},
		{"APP_ENV", "staging"},
		{"LOG_LEVEL", "loud"},
		{"RUN_TIMEOUT", "soon"},
		{"START_TIMEOUT", "1 minute"},
		{"RUNDECK_API_VERSION", "0"},
		{"RUNDECK_API_VERSION", "-3"},
	}
	for _, c := range cases {
		t.Run(c.name+"="+c.value, func(t *testing.T) {
			env := requiredEnv()
			env[c.name] = c.value
			cfg, err := FromEnv(getenv(env))
			if err == nil {
				t.Fatalf("FromEnv with %s=%q: want an error", c.name, c.value)
			}
			if !strings.Contains(err.Error(), c.name) {
				t.Errorf("error %q does not name %s", err, c.name)
			}
			if cfg != (Config{}) {
				t.Errorf("FromEnv returned %+v with an error, want the zero Config", cfg)
			}
		})
	}
}

func TestFromEnvZeroOrNegativeDuration(t *testing.T) {
	for _, name := range []string{"POLL_INTERVAL", "RUN_TIMEOUT", "START_TIMEOUT"} {
		for _, v := range []string{"0", "0s", "-5s"} {
			env := requiredEnv()
			env[name] = v
			_, err := FromEnv(getenv(env))
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%s=%q: err = %v, want one naming %s", name, v, err, name)
			}
		}
	}
}

func TestFromEnvBadURLNotQuoted(t *testing.T) {
	cases := []struct{ name, value string }{
		{"OIDC_ISSUER", "localhost:9000"},
		{"OIDC_ISSUER", "/realms/ops"},
		{"JIRA_BASE_URL", "ftp://jira.northwind.example"},
		{"JIRA_BASE_URL", "https://"},
		{"RUNDECK_BASE_URL", "https://admin:hunter2secret@rundeck.northwind.example"},
		{"RUNDECK_BASE_URL", "://bad url"},
	}
	for _, c := range cases {
		t.Run(c.name+"="+c.value, func(t *testing.T) {
			env := requiredEnv()
			env[c.name] = c.value
			_, err := FromEnv(getenv(env))
			if err == nil {
				t.Fatalf("FromEnv with %s=%q: want an error", c.name, c.value)
			}
			if !strings.Contains(err.Error(), c.name) {
				t.Errorf("error %q does not name %s", err, c.name)
			}
			if strings.Contains(err.Error(), c.value) {
				t.Errorf("error %q quotes the URL value", err)
			}
			if strings.Contains(err.Error(), "hunter2secret") {
				t.Errorf("error %q leaks the user info", err)
			}
		})
	}
}

func TestFromEnvMissingAndBadTogether(t *testing.T) {
	env := requiredEnv()
	delete(env, "OIDC_AUDIENCE")
	delete(env, "RUNDECK_API_TOKEN")
	env["POLL_INTERVAL"] = "fast"
	env["APP_ENV"] = "staging"
	_, err := FromEnv(getenv(env))
	if err == nil {
		t.Fatal("want an error")
	}
	msg := err.Error()
	for _, name := range []string{"OIDC_AUDIENCE", "RUNDECK_API_TOKEN", "POLL_INTERVAL", "APP_ENV"} {
		if !strings.Contains(msg, name) {
			t.Errorf("error %q does not mention %s", msg, name)
		}
	}
	// Missing names come before the bad values.
	if strings.Index(msg, "RUNDECK_API_TOKEN") > strings.Index(msg, "POLL_INTERVAL") {
		t.Errorf("error %q lists a bad value before a missing name", msg)
	}
}

func TestFromEnvErrorNeverContainsSecrets(t *testing.T) {
	env := map[string]string{
		"JIRA_API_TOKEN":    jiraSecret,
		"RUNDECK_API_TOKEN": rundeckSecret,
		"ANTHROPIC_API_KEY": anthropicSecret,
		"POLL_INTERVAL":     "fast",
	}
	_, err := FromEnv(getenv(env))
	if err == nil {
		t.Fatal("want an error")
	}
	for _, s := range []string{jiraSecret, rundeckSecret, anthropicSecret} {
		if strings.Contains(err.Error(), s) {
			t.Errorf("error %q contains a secret", err)
		}
	}
}

// logJSON logs cfg once through a JSON handler and returns the decoded line.
func logJSON(t *testing.T, cfg Config) (string, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("config", "config", cfg)
	var line map[string]any
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("log line is not JSON: %v: %s", err, buf.String())
	}
	group, ok := line["config"].(map[string]any)
	if !ok {
		t.Fatalf("config is not logged as a group: %s", buf.String())
	}
	return buf.String(), group
}

func TestLogValueRedactsSecrets(t *testing.T) {
	env := requiredEnv()
	env["ANTHROPIC_API_KEY"] = anthropicSecret
	cfg, err := FromEnv(getenv(env))
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	raw, group := logJSON(t, cfg)
	if !strings.Contains(raw, "[redacted]") {
		t.Errorf("log %s has no [redacted]", raw)
	}
	for _, s := range []string{jiraSecret, rundeckSecret, anthropicSecret} {
		if strings.Contains(raw, s) {
			t.Errorf("log %s contains a secret", raw)
		}
	}
	for _, k := range []string{"JIRA_API_TOKEN", "RUNDECK_API_TOKEN", "ANTHROPIC_API_KEY"} {
		if group[k] != "[redacted]" {
			t.Errorf("%s = %v, want [redacted]", k, group[k])
		}
	}
	want := map[string]any{
		"APP_ENV": "development", "ADDR": ":8080", "OIDC_ISSUER": "http://localhost:9000",
		"POLL_INTERVAL": "5s", "RUN_TIMEOUT": "1h0m0s", "START_TIMEOUT": "2m0s", "LOG_LEVEL": "INFO",
		"POLLER_ENABLED": false, "RUNDECK_API_VERSION": float64(60), "JIRA_EMAIL": "bot@northwind.example",
	}
	for k, v := range want {
		if group[k] != v {
			t.Errorf("%s = %#v, want %#v", k, group[k], v)
		}
	}
}

func TestLogValueUnsetSecret(t *testing.T) {
	cfg, err := FromEnv(getenv(requiredEnv()))
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	_, group := logJSON(t, cfg)
	if group["ANTHROPIC_API_KEY"] != "[unset]" {
		t.Errorf("ANTHROPIC_API_KEY = %v, want [unset]", group["ANTHROPIC_API_KEY"])
	}
	if group["JIRA_API_TOKEN"] != "[redacted]" {
		t.Errorf("JIRA_API_TOKEN = %v, want [redacted]", group["JIRA_API_TOKEN"])
	}
}
