package kit

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

var fixedNow = time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)

func fakeExporter(failSecond bool) Exporter {
	return Exporter{
		Provider: "fake",
		Version:  "v0.0.0-test",
		Setup: func(env Env, _ *HTTP) ([]Source, error) {
			key, err := env.Secret("FAKE_API_KEY")
			if err != nil {
				return nil, err
			}
			return []Source{
				{Name: "limits", Collect: func(_ context.Context, b *Batch) error {
					b.LimitUsed("weekly", WindowWeek, "", 0.25)
					b.LimitReset("weekly", WindowWeek, "", b.Now().Add(time.Hour))
					return nil
				}},
				{Name: "usage", Collect: func(_ context.Context, b *Batch) error {
					b.MonthRequests(Usage{Model: "m"}, 3)
					if failSecond {
						return errors.New("provider said no to key " + key)
					}
					return nil
				}},
			}, nil
		},
	}
}

func runFake(t *testing.T, e Exporter, env map[string]string, client *http.Client) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Run(e, Options{Getenv: envOf(env), Stdout: &out, Stderr: &errb, Now: func() time.Time { return fixedNow }, HTTPClient: client})
	return code, out.String(), errb.String()
}

func TestRunDryRun(t *testing.T) {
	code, out, errs := runFake(t, fakeExporter(false), map[string]string{"FAKE_API_KEY": "k-123", "DRY_RUN": "1", "BUDGET_USD": "20", "ACCOUNT_LABEL": "personal"}, nil)
	if code != ExitOK {
		t.Fatalf("code %d: %s", code, errs)
	}
	for _, want := range []string{
		`llm_limit_used_ratio{account="personal",instance="personal",job="fake-usage-exporter",limit="weekly",provider="fake",window="week"} 0.25`,
		`llm_requests_total{account="personal",instance="personal",job="fake-usage-exporter",model="m",provider="fake"} 3`,
		`llm_budget_usd{account="personal",instance="personal",job="fake-usage-exporter",provider="fake",scope="account",window="month"} 20`,
		`llm_exporter_success{account="personal",instance="personal",job="fake-usage-exporter",provider="fake",source="usage"} 1`,
		`llm_exporter_last_success_timestamp_seconds{account="personal",instance="personal",job="fake-usage-exporter",provider="fake",source="limits"} 1797330600`,
	} {
		if !strings.Contains(out, want+"\n") {
			t.Errorf("missing %s\n--- got\n%s", want, out)
		}
	}
	if !strings.Contains(errs, "nothing sent") {
		t.Fatal(errs)
	}
}

func TestRunFailedSourceKeepsTheOthersAndHidesTheSecret(t *testing.T) {
	code, out, errs := runFake(t, fakeExporter(true), map[string]string{"FAKE_API_KEY": "k-123", "DRY_RUN": "1"}, nil)
	if code != ExitFailed {
		t.Fatalf("code %d", code)
	}
	if strings.Contains(out, "llm_requests_total") {
		t.Fatal("series of the failed source were kept")
	}
	if !strings.Contains(out, `source="usage"} 0`) || !strings.Contains(out, "llm_limit_used_ratio") {
		t.Fatal(out)
	}
	if strings.Contains(out, `llm_exporter_last_success_timestamp_seconds{account="default",instance="default",job="fake-usage-exporter",provider="fake",source="usage"}`) {
		t.Fatal("last success sent for a failed source")
	}
	if strings.Contains(errs+out, "k-123") || !strings.Contains(errs, "[redacted]") {
		t.Fatalf("secret not hidden: %s", errs)
	}
}

func TestRunConfigErrors(t *testing.T) {
	if code, _, _ := runFake(t, fakeExporter(false), map[string]string{"DRY_RUN": "1"}, nil); code != ExitConfig {
		t.Fatalf("missing key: code %d", code)
	}
	if code, _, _ := runFake(t, fakeExporter(false), map[string]string{"FAKE_API_KEY": "k"}, nil); code != ExitConfig {
		t.Fatalf("missing METRICS_URL: code %d", code)
	}
}

func TestOptionsDefaults(t *testing.T) {
	o := Options{}.withDefaults()
	if o.Getenv == nil || o.Stdout != os.Stdout || o.Stderr != os.Stderr || o.Now == nil || o.HTTPClient == nil {
		t.Fatalf("%+v", o)
	}
	if o.Now().IsZero() {
		t.Fatal("the default clock is not running")
	}
	client := &http.Client{}
	if got := (Options{HTTPClient: client}).withDefaults().HTTPClient; got != client {
		t.Fatal("a given client was replaced")
	}
}

func TestMainExitsWithTheCodeOfRun(t *testing.T) {
	old := exit
	defer func() { exit = old }()
	code := -1
	exit = func(c int) { code = c }
	// No METRICS_URL and no DRY_RUN in the environment: a configuration error, nothing is read.
	t.Setenv("METRICS_URL", "")
	t.Setenv("DRY_RUN", "")
	Main(fakeExporter(false))
	if code != ExitConfig {
		t.Fatalf("exit code %d", code)
	}
}

func TestRunVersionDefaultsToDevInTheUserAgent(t *testing.T) {
	var agent string
	e := Exporter{Provider: "fake", Setup: func(_ Env, h *HTTP) ([]Source, error) {
		agent = h.userAgent
		return nil, nil
	}}
	if code, _, errs := runFake(t, e, map[string]string{"DRY_RUN": "1"}, nil); code != ExitOK {
		t.Fatal(errs)
	}
	if !strings.HasPrefix(agent, "fake-usage-exporter/dev (llm-usage-kit ") {
		t.Fatal(agent)
	}
}

func TestRunHandsTheSeriesToOnSeries(t *testing.T) {
	var got []Series
	var out, errb bytes.Buffer
	code := Run(fakeExporter(false), Options{
		Getenv: envOf(map[string]string{"FAKE_API_KEY": "k", "DRY_RUN": "1"}), Stdout: &out, Stderr: &errb,
		Now: func() time.Time { return fixedNow }, OnSeries: func(s []Series) { got = s },
	})
	if code != ExitOK || len(got) == 0 {
		t.Fatalf("code %d, %d series: %s", code, len(got), errb.String())
	}
	if len(got) != strings.Count(out.String(), "\n") {
		t.Fatalf("%d series handed over, %d printed", len(got), strings.Count(out.String(), "\n"))
	}
	for _, s := range got {
		if s.Label(LabelProvider) != "fake" || s.Label(LabelJob) == "" {
			t.Fatalf("no base labels: %s", s)
		}
	}
}

// Two sources that write the same series is a bug in the exporter: nothing is pushed.
func TestRunRefusesTheSameSeriesFromTwoSources(t *testing.T) {
	plan := func(_ context.Context, b *Batch) error { b.Plan("legacy", ""); return nil }
	e := Exporter{Provider: "fake", Setup: func(Env, *HTTP) ([]Source, error) {
		return []Source{{Name: "one", Collect: plan}, {Name: "two", Collect: plan}}, nil
	}}
	code, out, errs := runFake(t, e, map[string]string{"DRY_RUN": "1"}, nil)
	if code != ExitFailed || out != "" || !strings.Contains(errs, "internal: ") {
		t.Fatalf("code %d out %q: %s", code, out, errs)
	}
}

// A source that breaks the schema fails alone, like a source whose call failed.
func TestRunSchemaMistakeFailsOnlyThatSource(t *testing.T) {
	e := Exporter{Provider: "fake", Setup: func(Env, *HTTP) ([]Source, error) {
		return []Source{
			{Name: "good", Collect: func(_ context.Context, b *Batch) error { b.Plan("legacy", ""); return nil }},
			{Name: "bad", Collect: func(_ context.Context, b *Batch) error { b.LimitUsed("x", Window("year"), "", 1); return nil }},
		}, nil
	}}
	code, out, errs := runFake(t, e, map[string]string{"DRY_RUN": "1"}, nil)
	if code != ExitFailed || !strings.Contains(out, "llm_plan_info") || !strings.Contains(errs, `source bad: `) || !strings.Contains(errs, "failed sources: bad") {
		t.Fatalf("code %d: %s\n%s", code, errs, out)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestRunDryRunFailsWhenStdoutFails(t *testing.T) {
	var errb bytes.Buffer
	code := Run(fakeExporter(false), Options{
		Getenv: envOf(map[string]string{"FAKE_API_KEY": "key-1", "DRY_RUN": "1"}), Stdout: brokenWriter{}, Stderr: &errb,
	})
	if code != ExitFailed || !strings.Contains(errb.String(), "internal: disk full") {
		t.Fatalf("code %d: %s", code, errb.String())
	}
}

func TestPrintBackRefusesABrokenBody(t *testing.T) {
	if err := printBack(&bytes.Buffer{}, []byte{0x80}); err == nil {
		t.Fatal("a broken body was printed")
	}
}

func TestLoggerHidesEverySecretAndSkipsEmptyOnes(t *testing.T) {
	var w bytes.Buffer
	l := &logger{w: &w, secrets: []string{"", "alpha", "beta"}}
	l.printf("key %s and %s, twice %s", "alpha", "beta", "alpha")
	if got := w.String(); got != "key [redacted] and [redacted], twice [redacted]\n" {
		t.Fatalf("%q", got)
	}
}

func TestSetupErrorIsAConfigErrorAndIsRedacted(t *testing.T) {
	e := Exporter{Provider: "fake", Setup: func(env Env, _ *HTTP) ([]Source, error) {
		key, _ := env.Secret("FAKE_API_KEY")
		return nil, errors.New("cannot use " + key)
	}}
	code, _, errs := runFake(t, e, map[string]string{"FAKE_API_KEY": "k-777", "DRY_RUN": "1"}, nil)
	if code != ExitConfig || strings.Contains(errs, "k-777") || !strings.Contains(errs, "config: cannot use [redacted]") {
		t.Fatalf("code %d: %s", code, errs)
	}
}
