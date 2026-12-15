// Package kit is the shared core of the *-usage-exporter family. An exporter reads one AI
// provider's usage, limits and spend, writes them through a Batch (which only knows the common
// schema), and kit.Main does the rest: configuration from the environment, the exporter's own
// health series, the remote_write push (or a dry run), and the exit code.
//
// Exit codes: 0 every source was read and the series reached the receiver; 1 a source failed or
// the receiver refused the data (the series of the sources that worked are still pushed);
// 2 the configuration is wrong, nothing was read or sent.
package kit

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/vinitu/llm-usage-kit/internal/remotewrite"
)

// Exit codes.
const (
	ExitOK     = 0
	ExitFailed = 1
	ExitConfig = 2
)

// runTimeout bounds one whole run, every source together.
const runTimeout = 60 * time.Second

// Source is one call (or a few) to the provider that fills a batch. A failed source pushes
// llm_exporter_success 0 and none of its series; the other sources are not affected.
type Source struct {
	Name    string
	Collect func(ctx context.Context, b *Batch) error
}

// Exporter describes one provider's exporter.
type Exporter struct {
	// Provider is the value of the provider label: lowercase, for example "ollama".
	Provider string
	// Version is the exporter's own version, for the User-Agent.
	Version string
	// Setup reads the exporter's own variables and returns its sources. An error is a
	// configuration error (exit 2).
	Setup func(env Env, client *HTTP) ([]Source, error)
}

// Options replace the process environment, clock, output and HTTP client in tests.
type Options struct {
	Getenv     func(string) string
	Stdout     io.Writer
	Stderr     io.Writer
	Now        func() time.Time
	HTTPClient *http.Client
	// OnSeries, when set, receives the final series of the run (base labels included) just
	// before they are encoded. Package kittest uses it.
	OnSeries func([]Series)
}

func (o Options) withDefaults() Options {
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.Stdout == nil {
		o.Stdout = os.Stdout
	}
	if o.Stderr == nil {
		o.Stderr = os.Stderr
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.HTTPClient == nil {
		o.HTTPClient = &http.Client{}
	}
	return o
}

// exit is os.Exit; a test replaces it.
var exit = os.Exit

// Main runs the exporter once and exits with its exit code.
func Main(e Exporter) {
	exit(Run(e, Options{}))
}

// logger writes the run's messages. Every secret read during the run is replaced in every
// message, whatever code built it.
type logger struct {
	w       io.Writer
	secrets []string
}

func (l *logger) printf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	for _, s := range l.secrets {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, "[redacted]")
		}
	}
	_, _ = fmt.Fprintln(l.w, msg)
}

// Run runs the exporter once and returns the exit code.
func Run(e Exporter, o Options) int {
	o = o.withDefaults()
	log := &logger{w: o.Stderr}

	cfg, err := loadConfig(o.Getenv, e.Provider, &log.secrets)
	if err != nil {
		log.printf("config: %v", err)
		return ExitConfig
	}
	version := e.Version
	if version == "" {
		version = "dev"
	}
	userAgent := fmt.Sprintf("%s-usage-exporter/%s (llm-usage-kit %s)", e.Provider, version, kitVersion())
	sources, err := e.Setup(Env{getenv: o.Getenv, secrets: &log.secrets}, newHTTP(o.HTTPClient, userAgent))
	if err != nil {
		log.printf("config: %v", err)
		return ExitConfig
	}

	start := o.Now()
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	all, failed := collect(ctx, sources, start, log.printf)
	all.set(MetricExporterDuration, false, o.Now().Sub(start).Seconds())
	if cfg.HasBudget {
		all.set(MetricBudgetUSD, false, cfg.BudgetUSD, LabelWindow, string(WindowMonth), LabelScope, "account")
	}
	series, err := finish(all, cfg, e.Provider)
	if err != nil {
		log.printf("internal: %v", err)
		return ExitFailed
	}
	if o.OnSeries != nil {
		o.OnSeries(series)
	}

	body := remotewrite.Encode(wire(series), start.UnixMilli())
	if cfg.DryRun {
		if err := printBack(o.Stdout, body); err != nil {
			log.printf("internal: %v", err)
			return ExitFailed
		}
		log.printf("dry run: %d series, %d bytes, nothing sent; failed sources: %s", len(series), len(body), listOrNone(failed))
	} else {
		if err := push(ctx, o.HTTPClient, cfg, userAgent, body); err != nil {
			log.printf("push: %v", err)
			return ExitFailed
		}
		log.printf("pushed %d series; failed sources: %s", len(series), listOrNone(failed))
	}
	if len(failed) > 0 {
		return ExitFailed
	}
	return ExitOK
}

// collect runs every source into its own batch and merges the ones that worked. A failed source
// contributes only llm_exporter_success 0.
func collect(ctx context.Context, sources []Source, start time.Time, logf func(string, ...any)) (*Batch, []string) {
	all := NewBatch(start)
	var failed []string
	for _, src := range sources {
		b := NewBatch(start)
		err := src.Collect(ctx, b)
		if err == nil {
			err = b.Err()
		}
		if err != nil {
			logf("source %s: %v", src.Name, err)
			failed = append(failed, src.Name)
			all.set(MetricExporterSuccess, false, 0, LabelSource, src.Name)
			continue
		}
		all.merge(b)
		all.set(MetricExporterSuccess, false, 1, LabelSource, src.Name)
		all.set(MetricExporterLastSuccess, false, float64(start.Unix()), LabelSource, src.Name)
	}
	return all, failed
}

// finish returns the series of the merged batch with the base labels on every one.
func finish(all *Batch, cfg Config, provider string) ([]Series, error) {
	if err := all.Err(); err != nil {
		return nil, err
	}
	return withBase(all.Series(), []Label{
		{LabelJob, cfg.Job},
		{LabelInstance, cfg.Instance},
		{LabelProvider, provider},
		{LabelAccount, cfg.Account},
	})
}

// wire converts the series to the type of the encoder.
func wire(series []Series) []remotewrite.Series {
	out := make([]remotewrite.Series, 0, len(series))
	for _, s := range series {
		labels := make([]remotewrite.Label, 0, len(s.Labels))
		for _, l := range s.Labels {
			labels = append(labels, remotewrite.Label{Name: l.Name, Value: l.Value})
		}
		out = append(out, remotewrite.Series{Labels: labels, Value: s.Value})
	}
	return out
}

// printBack decodes the payload that would be sent and prints its series: a dry run proves the
// encoding, not only the collection.
func printBack(w io.Writer, body []byte) error {
	back, _, err := remotewrite.Decode(body)
	if err != nil {
		return err
	}
	for _, s := range back {
		labels := make([]Label, 0, len(s.Labels))
		for _, l := range s.Labels {
			labels = append(labels, Label{l.Name, l.Value})
		}
		if _, err := fmt.Fprintln(w, Series{Labels: labels, Value: s.Value}.String()); err != nil {
			return err
		}
	}
	return nil
}

func listOrNone(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	return strings.Join(l, ", ")
}
