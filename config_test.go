package kit

import "testing"

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestConfig(t *testing.T) {
	ok := []map[string]string{
		{"DRY_RUN": "1"},
		{"METRICS_URL": "http://prometheus:9090/api/v1/write"},
		{"METRICS_URL": "https://p.example/api/v1/write", "METRICS_USER": "u", "METRICS_PASSWORD": "p"},
		{"METRICS_URL": "http://127.0.0.1:9090/w", "METRICS_USER": "u", "METRICS_PASSWORD": "p"},
		{"DRY_RUN": "yes", "BUDGET_USD": "12.5"},
	}
	for _, m := range ok {
		var s []string
		if _, err := loadConfig(envOf(m), "x", &s); err != nil {
			t.Errorf("%v: %v", m, err)
		}
	}
	bad := []map[string]string{
		{},
		{"METRICS_URL": "ftp://x/y"},
		{"METRICS_URL": "http://u:p@x/y"},
		{"METRICS_URL": "http://p.example/w", "METRICS_USER": "u", "METRICS_PASSWORD": "p"},
		{"DRY_RUN": "1", "METRICS_USER": "u"},
		{"DRY_RUN": "maybe"},
		{"DRY_RUN": "1", "BUDGET_USD": "-1"},
		{"DRY_RUN": "1", "BUDGET_USD": "ten"},
	}
	for _, m := range bad {
		var s []string
		if _, err := loadConfig(envOf(m), "x", &s); err == nil {
			t.Errorf("%v: accepted", m)
		}
	}
}

func TestConfigDefaults(t *testing.T) {
	var s []string
	c, err := loadConfig(envOf(map[string]string{"DRY_RUN": "1"}), "ollama", &s)
	if err != nil {
		t.Fatal(err)
	}
	if c.Job != "ollama-usage-exporter" || c.Account != "default" || c.Instance != "default" || c.HasBudget {
		t.Fatalf("%+v", c)
	}
}

func TestConfigValues(t *testing.T) {
	var secrets []string
	c, err := loadConfig(envOf(map[string]string{
		"METRICS_URL": "http://localhost:9090/api/v1/write", "METRICS_USER": "u", "METRICS_PASSWORD": " pw-1 ",
		"ACCOUNT_LABEL": " work \n", "JOB_LABEL": "llm", "INSTANCE_LABEL": "mac", "BUDGET_USD": "0", "DRY_RUN": "NO",
	}), "ollama", &secrets)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		MetricsURL: "http://localhost:9090/api/v1/write", MetricsUser: "u", MetricsPassword: "pw-1",
		Account: "work", Job: "llm", Instance: "mac", HasBudget: true,
	}
	if c != want {
		t.Fatalf("got %+v\nwant %+v", c, want)
	}
	if len(secrets) != 1 || secrets[0] != "pw-1" {
		t.Fatalf("the receiver password is not on the redaction list: %v", secrets)
	}
}

func TestConfigMoreRefusals(t *testing.T) {
	for name, m := range map[string]map[string]string{
		"budget that is NaN":             {"DRY_RUN": "1", "BUDGET_USD": "NaN"},
		"password without a user":        {"DRY_RUN": "1", "METRICS_PASSWORD": "p"},
		"receiver without a host":        {"METRICS_URL": "http://"},
		"receiver URL that cannot parse": {"METRICS_URL": "http://[::1"},
		"basic auth to a plain LAN host": {"METRICS_URL": "http://10.0.0.5/w", "METRICS_USER": "u", "METRICS_PASSWORD": "p"},
	} {
		var s []string
		if _, err := loadConfig(envOf(m), "x", &s); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseBoolAndIsLocal(t *testing.T) {
	for v, want := range map[string]bool{"": false, "0": false, "false": false, "No": false, "1": true, "TRUE": true, "yes": true} {
		if got, err := parseBool(v); err != nil || got != want {
			t.Errorf("parseBool(%q) = %v, %v", v, got, err)
		}
	}
	if _, err := parseBool("on"); err == nil {
		t.Error(`parseBool("on") accepted`)
	}
	for host, want := range map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true, "10.0.0.5": false, "prometheus": false, "": false} {
		if got := isLocal(host); got != want {
			t.Errorf("isLocal(%q) = %v", host, got)
		}
	}
}
