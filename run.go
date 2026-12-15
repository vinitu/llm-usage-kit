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
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime/debug"
	"strings"
	"time"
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
}

// Main runs the exporter once and exits with its exit code.
func Main(e Exporter) {
	os.Exit(Run(e, Options{}))
}

// Run runs the exporter once and returns the exit code.
func Run(e Exporter, o Options) int {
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
	var secrets []string
	logf := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		for _, s := range secrets {
			if s != "" {
				msg = strings.ReplaceAll(msg, s, "[redacted]")
			}
		}
		_, _ = fmt.Fprintln(o.Stderr, msg)
	}

	cfg, err := loadConfig(o.Getenv, e.Provider, &secrets)
	if err != nil {
		logf("config: %v", err)
		return ExitConfig
	}
	version := e.Version
	if version == "" {
		version = "dev"
	}
	client := newHTTP(o.HTTPClient, fmt.Sprintf("%s-usage-exporter/%s (llm-usage-kit %s)", e.Provider, version, kitVersion()))
	sources, err := e.Setup(Env{getenv: o.Getenv, secrets: &secrets}, client)
	if err != nil {
		logf("config: %v", err)
		return ExitConfig
	}

	start := o.Now()
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	all, failed := collect(ctx, sources, start, logf)
	all.set(MetricExporterDuration, false, o.Now().Sub(start).Seconds())
	if cfg.HasBudget {
		all.set(MetricBudgetUSD, false, cfg.BudgetUSD, LabelWindow, string(WindowMonth), LabelScope, "account")
	}
	if err := all.Err(); err != nil {
		logf("internal: %v", err)
		return ExitFailed
	}
	series, err := withBase(all.list(), []Label{
		{LabelJob, cfg.Job},
		{LabelInstance, cfg.Instance},
		{LabelProvider, e.Provider},
		{LabelAccount, cfg.Account},
	})
	if err != nil {
		logf("internal: %v", err)
		return ExitFailed
	}

	body := snappyEncode(encodeWriteRequest(series, start.UnixMilli()))
	if cfg.DryRun {
		if err := printBack(o.Stdout, body); err != nil {
			logf("internal: %v", err)
			return ExitFailed
		}
		logf("dry run: %d series, %d bytes, nothing sent; failed sources: %s", len(series), len(body), listOrNone(failed))
	} else {
		if err := push(ctx, o.HTTPClient, cfg, client.userAgent, body); err != nil {
			logf("push: %v", err)
			return ExitFailed
		}
		logf("pushed %d series; failed sources: %s", len(series), listOrNone(failed))
	}
	if len(failed) > 0 {
		return ExitFailed
	}
	return ExitOK
}

// collect runs every source into its own batch and merges the ones that worked. A failed source
// contributes only llm_exporter_success 0.
func collect(ctx context.Context, sources []Source, start time.Time, logf func(string, ...any)) (*Batch, []string) {
	all := newBatch(start)
	var failed []string
	for _, src := range sources {
		b := newBatch(start)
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
		for _, s := range b.list() {
			pairs := make([]string, 0, 2*len(s.Labels))
			for _, l := range s.Labels {
				if l.Name != LabelMetricName {
					pairs = append(pairs, l.Name, l.Value)
				}
			}
			all.set(s.Name(), false, s.Value, pairs...)
		}
		all.set(MetricExporterSuccess, false, 1, LabelSource, src.Name)
		all.set(MetricExporterLastSuccess, false, float64(start.Unix()), LabelSource, src.Name)
	}
	return all, failed
}

// printBack decodes the payload that would be sent and prints its series: a dry run proves the
// encoding, not only the collection.
func printBack(w io.Writer, body []byte) error {
	raw, err := snappyDecode(body)
	if err != nil {
		return err
	}
	back, _, err := decodeWriteRequest(raw)
	if err != nil {
		return err
	}
	for _, s := range back {
		if _, err := fmt.Fprintln(w, s.String()); err != nil {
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

// push POSTs one remote_write body. It does not follow redirects, and its errors carry the
// status only.
func push(ctx context.Context, base *http.Client, cfg Config, userAgent string, body []byte) error {
	c := *base
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if c.Timeout == 0 {
		c.Timeout = 20 * time.Second
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.MetricsURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("cannot build the request")
	}
	req.Header.Set("Content-Encoding", "snappy")
	req.Header.Set("Content-Type", "application/x-protobuf")
	req.Header.Set("X-Prometheus-Remote-Write-Version", "0.1.0")
	req.Header.Set("User-Agent", userAgent)
	if cfg.MetricsUser != "" {
		req.SetBasicAuth(cfg.MetricsUser, cfg.MetricsPassword)
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("receiver answered HTTP %d", resp.StatusCode)
	}
	return nil
}

// kitVersion is the version of this module as recorded in the binary's build info.
func kitVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	for _, d := range info.Deps {
		if d.Path == "github.com/vinitu/llm-usage-kit" {
			return d.Version
		}
	}
	if info.Main.Path == "github.com/vinitu/llm-usage-kit" {
		return "devel"
	}
	return "unknown"
}
