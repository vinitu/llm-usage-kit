// Package kittest helps test an exporter built on llm-usage-kit: it runs the exporter in a dry
// run with a fixed clock and an environment given as a map, and gives the resulting series back
// for asserts. Nothing is read from the process environment and nothing is sent.
//
//	res := kittest.Run(t, exporter, map[string]string{"OLLAMA_API_KEY": "test-key"})
//	res.WantCode(t, kit.ExitOK)
//	res.Want(t, 0.28, kit.MetricLimitUsedRatio, "limit", "session", "window", "session")
package kittest

import (
	"bytes"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	kit "github.com/vinitu/llm-usage-kit"
)

// Now is the default clock of a run: 2026-12-15 10:30 UTC.
var Now = time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)

// Option changes how Run runs the exporter.
type Option func(*kit.Options)

// At fixes the clock of the run.
func At(now time.Time) Option {
	return func(o *kit.Options) { o.Now = func() time.Time { return now } }
}

// Client sets the HTTP client of the run, for example the client of an httptest server.
func Client(c *http.Client) Option {
	return func(o *kit.Options) { o.HTTPClient = c }
}

// Result is what a run left behind.
type Result struct {
	// Code is the exit code.
	Code int
	// Series are the final series, base labels included. Empty when the run stopped before
	// collecting (a configuration error).
	Series []kit.Series
	// Stdout holds the series as a dry run prints them; Stderr holds the messages.
	Stdout, Stderr string
}

// Run runs the exporter once. DRY_RUN is set to 1 unless env sets it or METRICS_URL.
func Run(t testing.TB, e kit.Exporter, env map[string]string, opts ...Option) Result {
	t.Helper()
	vars := map[string]string{}
	for k, v := range env {
		vars[k] = v
	}
	if _, ok := vars["DRY_RUN"]; !ok && vars["METRICS_URL"] == "" {
		vars["DRY_RUN"] = "1"
	}
	var res Result
	var out, errs bytes.Buffer
	o := kit.Options{
		Getenv:   func(k string) string { return vars[k] },
		Stdout:   &out,
		Stderr:   &errs,
		Now:      func() time.Time { return Now },
		OnSeries: func(s []kit.Series) { res.Series = s },
	}
	for _, opt := range opts {
		opt(&o)
	}
	res.Code = kit.Run(e, o)
	res.Stdout, res.Stderr = out.String(), errs.String()
	return res
}

// Find returns the series of a metric whose labels, base labels aside, are exactly the given
// name/value pairs.
func (r Result) Find(metric string, labels ...string) (kit.Series, bool) {
	return find(r.Series, metric, labels)
}

// Has reports whether any series of the metric exists, whatever its labels.
func (r Result) Has(metric string) bool {
	return has(r.Series, metric)
}

// Want fails the test unless the series exists and has the value (within 1e-9).
func (r Result) Want(t testing.TB, value float64, metric string, labels ...string) {
	t.Helper()
	want(t, r.Series, value, metric, labels)
}

// WantNone fails the test when a series of the metric exists.
func (r Result) WantNone(t testing.TB, metric string) {
	t.Helper()
	if r.Has(metric) {
		t.Errorf("%s: unexpected series\n%s", metric, dump(r.Series))
	}
}

// WantCode fails the test, with the messages of the run, unless the exit code is code.
func (r Result) WantCode(t testing.TB, code int) {
	t.Helper()
	if r.Code != code {
		t.Fatalf("exit code %d, want %d\n%s", r.Code, code, r.Stderr)
	}
}

// WantNoSecret fails the test when the secret appears in anything the run printed.
func (r Result) WantNoSecret(t testing.TB, secret string) {
	t.Helper()
	if secret != "" && strings.Contains(r.Stdout+r.Stderr, secret) {
		t.Fatal("a secret was printed")
	}
}

// Batch is a batch outside a run, for tests of an exporter's mapping code alone.
type Batch struct {
	*kit.Batch
}

// NewBatch returns an empty batch whose clock is Now.
func NewBatch() Batch {
	return Batch{kit.NewBatch(Now)}
}

// NewBatchAt returns an empty batch with the given clock.
func NewBatchAt(now time.Time) Batch {
	return Batch{kit.NewBatch(now)}
}

// Find returns the series of a metric whose labels are exactly the given name/value pairs.
func (b Batch) Find(metric string, labels ...string) (kit.Series, bool) {
	return find(b.Series(), metric, labels)
}

// Has reports whether any series of the metric exists.
func (b Batch) Has(metric string) bool {
	return has(b.Series(), metric)
}

// Want fails the test unless the series exists and has the value (within 1e-9).
func (b Batch) Want(t testing.TB, value float64, metric string, labels ...string) {
	t.Helper()
	want(t, b.Series(), value, metric, labels)
}

// WantNone fails the test when a series of the metric exists.
func (b Batch) WantNone(t testing.TB, metric string) {
	t.Helper()
	if b.Has(metric) {
		t.Errorf("%s: unexpected series\n%s", metric, dump(b.Series()))
	}
}

func isBase(name string) bool {
	if name == kit.LabelMetricName {
		return true
	}
	for _, b := range kit.BaseLabels {
		if b == name {
			return true
		}
	}
	return false
}

// key renders the labels that tell series of one metric apart, sorted by name.
func key(pairs []string) string {
	parts := make([]string, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, pairs[i]+"="+pairs[i+1])
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

func ownLabels(s kit.Series) []string {
	var pairs []string
	for _, l := range s.Labels {
		if !isBase(l.Name) {
			pairs = append(pairs, l.Name, l.Value)
		}
	}
	return pairs
}

func find(series []kit.Series, metric string, labels []string) (kit.Series, bool) {
	wanted := key(labels)
	for _, s := range series {
		if s.Name() == metric && key(ownLabels(s)) == wanted {
			return s, true
		}
	}
	return kit.Series{}, false
}

func has(series []kit.Series, metric string) bool {
	for _, s := range series {
		if s.Name() == metric {
			return true
		}
	}
	return false
}

func want(t testing.TB, series []kit.Series, value float64, metric string, labels []string) {
	t.Helper()
	if len(labels)%2 != 0 {
		t.Fatalf("%s: labels must be name, value pairs", metric)
	}
	s, ok := find(series, metric, labels)
	if !ok {
		t.Errorf("%s{%s}: no such series\n%s", metric, key(labels), dump(series))
		return
	}
	if d := s.Value - value; d > 1e-9 || d < -1e-9 {
		t.Errorf("%s{%s} = %v, want %v", metric, key(labels), s.Value, value)
	}
}

func dump(series []kit.Series) string {
	var b strings.Builder
	b.WriteString("series:\n")
	for _, s := range series {
		fmt.Fprintf(&b, "  %s{%s} %v\n", s.Name(), key(ownLabels(s)), s.Value)
	}
	return b.String()
}
