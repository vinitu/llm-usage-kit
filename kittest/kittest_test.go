package kittest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	kit "github.com/vinitu/llm-usage-kit"
)

// recorder stands in for *testing.T, so the helpers' own failures can be asserted.
type recorder struct {
	testing.TB
	errors, fatals []string
}

func (r *recorder) Helper() {}
func (r *recorder) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}
func (r *recorder) Fatalf(format string, args ...any) {
	r.fatals = append(r.fatals, fmt.Sprintf(format, args...))
}
func (r *recorder) Fatal(args ...any) { r.fatals = append(r.fatals, fmt.Sprint(args...)) }
func (r *recorder) failed() bool      { return len(r.errors)+len(r.fatals) > 0 }

// demo is an exporter with one good source and, on request, one that fails and names its key.
func demo(fail bool) kit.Exporter {
	return kit.Exporter{Provider: "demo", Version: "test", Setup: func(env kit.Env, h *kit.HTTP) ([]kit.Source, error) {
		key, err := env.Secret("DEMO_API_KEY")
		if err != nil {
			return nil, err
		}
		base := env.Get("DEMO_BASE_URL", "")
		sources := []kit.Source{{Name: "limits", Collect: func(ctx context.Context, b *kit.Batch) error {
			b.LimitUsed("weekly", kit.WindowWeek, "", 0.25)
			b.LimitReset("weekly", kit.WindowWeek, "", b.Now().Add(time.Hour))
			b.MonthRequests(kit.Usage{Model: "m-1"}, 7)
			if base != "" {
				var out map[string]any
				return h.GetJSON(ctx, base+"/ping", nil, &out)
			}
			return nil
		}}}
		if fail {
			sources = append(sources, kit.Source{Name: "broken", Collect: func(context.Context, *kit.Batch) error {
				return errors.New("refused key " + key)
			}})
		}
		return sources, nil
	}}
}

func TestRunGivesTheSeriesOfADryRun(t *testing.T) {
	res := Run(t, demo(false), map[string]string{"DEMO_API_KEY": "key-12345", "ACCOUNT_LABEL": "personal"})
	res.WantCode(t, kit.ExitOK)
	res.WantNoSecret(t, "key-12345")
	res.Want(t, 0.25, kit.MetricLimitUsedRatio, "limit", "weekly", "window", "week")
	res.Want(t, float64(Now.Add(time.Hour).Unix()), kit.MetricLimitResetTimestamp, "window", "week", "limit", "weekly")
	res.Want(t, 7, kit.MetricRequestsTotal, "model", "m-1")
	res.Want(t, 1, kit.MetricExporterSuccess, "source", "limits")
	res.WantNone(t, kit.MetricSpendUSD)
	if !res.Has(kit.MetricExporterDuration) || res.Has(kit.MetricBalanceUSD) {
		t.Fatal("Has is wrong")
	}
	s, ok := res.Find(kit.MetricRequestsTotal, "model", "m-1")
	if !ok || s.Label(kit.LabelAccount) != "personal" || s.Label(kit.LabelProvider) != "demo" {
		t.Fatalf("base labels: %s", s)
	}
	if _, ok := res.Find(kit.MetricRequestsTotal); ok {
		t.Fatal("Find matched a series with more labels than asked for")
	}
	if !strings.Contains(res.Stdout, "llm_requests_total{") || !strings.Contains(res.Stderr, "dry run") {
		t.Fatalf("stdout or stderr missing:\n%s\n%s", res.Stdout, res.Stderr)
	}
}

func TestRunOptionsAndEnvironment(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	at := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	env := map[string]string{"DEMO_API_KEY": "key-12345", "DEMO_BASE_URL": srv.URL}
	res := Run(t, demo(false), env, At(at), Client(srv.Client()))
	res.WantCode(t, kit.ExitOK)
	res.Want(t, float64(at.Unix()), kit.MetricExporterLastSuccess, "source", "limits")
	if gotPath != "/ping" {
		t.Fatalf("the client option was not used: %q", gotPath)
	}
	if _, set := env["DRY_RUN"]; set {
		t.Fatal("Run changed the caller's map")
	}
}

func TestRunPushesWhenAReceiverIsGiven(t *testing.T) {
	pushed := 0
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { pushed++ }))
	defer srv.Close()
	res := Run(t, demo(false), map[string]string{"DEMO_API_KEY": "key-12345", "METRICS_URL": srv.URL}, Client(srv.Client()))
	res.WantCode(t, kit.ExitOK)
	if pushed != 1 || res.Stdout != "" || len(res.Series) == 0 {
		t.Fatalf("pushed %d times, stdout %q", pushed, res.Stdout)
	}
	// DRY_RUN given by the caller is kept as it is.
	if res := Run(t, demo(false), map[string]string{"DEMO_API_KEY": "key-12345", "DRY_RUN": "0"}); res.Code != kit.ExitConfig {
		t.Fatalf("DRY_RUN=0 without a receiver: code %d", res.Code)
	}
}

func TestRunFailuresAreReported(t *testing.T) {
	res := Run(t, demo(true), map[string]string{"DEMO_API_KEY": "key-12345"})
	res.WantCode(t, kit.ExitFailed)
	res.WantNoSecret(t, "key-12345")
	res.Want(t, 0, kit.MetricExporterSuccess, "source", "broken")

	missing := Run(t, demo(false), nil)
	missing.WantCode(t, kit.ExitConfig)
	if len(missing.Series) != 0 {
		t.Fatal("series after a configuration error")
	}
}

func TestAssertsFailWhenTheyShould(t *testing.T) {
	res := Run(t, demo(true), map[string]string{"DEMO_API_KEY": "key-12345"})
	leaky := res
	leaky.Stderr += " key-12345"

	for name, check := range map[string]func(testing.TB){
		"a wrong value":        func(tb testing.TB) { res.Want(tb, 0.5, kit.MetricLimitUsedRatio, "limit", "weekly", "window", "week") },
		"a missing series":     func(tb testing.TB) { res.Want(tb, 1, kit.MetricPlanInfo, "plan", "x") },
		"labels not in pairs":  func(tb testing.TB) { res.Want(tb, 7, kit.MetricRequestsTotal, "model") },
		"an unexpected metric": func(tb testing.TB) { res.WantNone(tb, kit.MetricRequestsTotal) },
		"a wrong exit code":    func(tb testing.TB) { res.WantCode(tb, kit.ExitOK) },
		"a printed secret":     func(tb testing.TB) { leaky.WantNoSecret(tb, "key-12345") },
	} {
		rec := &recorder{}
		check(rec)
		if !rec.failed() {
			t.Errorf("%s: the helper did not fail the test", name)
		}
	}

	rec := &recorder{}
	res.Want(rec, 1, kit.MetricPlanInfo, "plan", "x")
	if len(rec.errors) != 1 || !strings.Contains(rec.errors[0], "llm_requests_total{model=m-1} 7") {
		t.Fatalf("a failed Want should list the series it has: %v", rec.errors)
	}
	ok := &recorder{}
	res.WantNoSecret(ok, "")
	res.WantNoSecret(ok, "never-printed")
	res.WantCode(ok, kit.ExitFailed)
	res.WantNone(ok, kit.MetricPlanInfo)
	if ok.failed() {
		t.Fatalf("helpers failed on good input: %v %v", ok.errors, ok.fatals)
	}
}

func TestBatchHelpers(t *testing.T) {
	b := NewBatch()
	if !b.Now().Equal(Now) {
		t.Fatal("NewBatch does not use Now")
	}
	at := time.Date(2030, 5, 1, 0, 0, 0, 0, time.UTC)
	if got := NewBatchAt(at).Now(); !got.Equal(at) {
		t.Fatalf("NewBatchAt: %v", got)
	}
	b.Plan("legacy", "")
	b.MonthRequests(kit.Usage{Model: "m-1"}, 2)
	b.MonthRequests(kit.Usage{Model: "m-1"}, 3)
	b.Want(t, 1, kit.MetricPlanInfo, "plan", "legacy")
	b.Want(t, 5, kit.MetricRequestsTotal, "model", "m-1")
	b.WantNone(t, kit.MetricSpendUSD)
	if !b.Has(kit.MetricPlanInfo) || b.Has(kit.MetricSpendUSD) {
		t.Fatal("Has is wrong")
	}
	if _, ok := b.Find(kit.MetricRequestsTotal, "model", "m-2"); ok {
		t.Fatal("Find matched another model")
	}
	rec := &recorder{}
	b.Want(rec, 9, kit.MetricRequestsTotal, "model", "m-1")
	b.WantNone(rec, kit.MetricPlanInfo)
	if len(rec.errors) != 2 {
		t.Fatalf("expected two failures, got %v", rec.errors)
	}
}
