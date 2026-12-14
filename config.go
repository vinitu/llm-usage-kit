package kit

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// Config is the part of the configuration every exporter shares. It comes from the environment
// only; see the README for the list.
type Config struct {
	MetricsURL      string
	MetricsUser     string
	MetricsPassword string
	Account         string
	Job             string
	Instance        string
	DryRun          bool
	BudgetUSD       float64
	HasBudget       bool
}

// Env reads the exporter's own variables. Values read with Secret are hidden from every message
// the run prints, whatever code builds the message.
type Env struct {
	getenv  func(string) string
	secrets *[]string
}

// Get returns the variable, or def when it is unset or empty.
func (e Env) Get(name, def string) string {
	if v := strings.TrimSpace(e.getenv(name)); v != "" {
		return v
	}
	return def
}

// Secret returns a required secret (an API key, a token). The value is never printed: the run
// replaces it in every message it writes.
func (e Env) Secret(name string) (string, error) {
	v := strings.TrimSpace(e.getenv(name))
	if v == "" {
		return "", fmt.Errorf("%s is required", name)
	}
	*e.secrets = append(*e.secrets, v)
	return v, nil
}

// URL returns a base URL variable, or def. It must be http or https and carry no login.
func (e Env) URL(name, def string) (string, error) {
	v := e.Get(name, def)
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%s must be an http or https URL", name)
	}
	if u.User != nil {
		return "", fmt.Errorf("%s must not carry a login", name)
	}
	return strings.TrimRight(v, "/"), nil
}

func loadConfig(getenv func(string) string, provider string, secrets *[]string) (Config, error) {
	env := Env{getenv: getenv, secrets: secrets}
	c := Config{
		MetricsURL:      env.Get("METRICS_URL", ""),
		MetricsUser:     env.Get("METRICS_USER", ""),
		MetricsPassword: strings.TrimSpace(getenv("METRICS_PASSWORD")),
		Account:         cleanLabel(env.Get("ACCOUNT_LABEL", "default")),
		Job:             cleanLabel(env.Get("JOB_LABEL", provider+"-usage-exporter")),
	}
	if c.MetricsPassword != "" {
		*secrets = append(*secrets, c.MetricsPassword)
	}
	c.Instance = cleanLabel(env.Get("INSTANCE_LABEL", c.Account))

	dry, err := parseBool(env.Get("DRY_RUN", ""))
	if err != nil {
		return c, errors.New("DRY_RUN must be 1, true, yes, 0, false or no")
	}
	c.DryRun = dry

	if b := env.Get("BUDGET_USD", ""); b != "" {
		v, err := strconv.ParseFloat(b, 64)
		if err != nil || v < 0 || v != v {
			return c, errors.New("BUDGET_USD must be a number, 0 or more")
		}
		c.BudgetUSD, c.HasBudget = v, true
	}

	if (c.MetricsUser == "") != (c.MetricsPassword == "") {
		return c, errors.New("METRICS_USER and METRICS_PASSWORD go together")
	}
	if c.MetricsURL == "" {
		if !c.DryRun {
			return c, errors.New("METRICS_URL is required unless DRY_RUN is set")
		}
		return c, nil
	}
	u, err := url.Parse(c.MetricsURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return c, errors.New("METRICS_URL must be an http or https URL")
	}
	if u.User != nil {
		return c, errors.New("METRICS_URL must not carry a login; use METRICS_USER and METRICS_PASSWORD")
	}
	if c.MetricsUser != "" && u.Scheme != "https" && !isLocal(u.Hostname()) {
		return c, errors.New("basic auth is sent only over https, or to localhost")
	}
	return c, nil
}

func parseBool(v string) (bool, error) {
	switch strings.ToLower(v) {
	case "", "0", "false", "no":
		return false, nil
	case "1", "true", "yes":
		return true, nil
	}
	return false, errors.New("not a boolean")
}

func isLocal(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
