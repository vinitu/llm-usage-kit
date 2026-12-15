package kit

import (
	"fmt"
	"net/url"
	"strings"
)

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
