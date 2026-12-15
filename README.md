# llm-usage-kit

The shared Go module of the `*-usage-exporter` family. Each exporter reads one AI provider's usage,
limits and spend once, pushes the values to Prometheus with `remote_write`, and exits. This module
holds everything they have in common, so all of them speak one metric schema:

- the **schema**: metric names, label names and the allowed label values;
- the **Batch**: the only way an exporter writes a series. It cannot invent a metric or a label;
- the **run**: configuration from the environment, the exporter's own health series, the
  `remote_write` push (or a dry run), and the exit code.

It uses the Go standard library only.

| Exporter | Provider |
|---|---|
| [ollama-usage-exporter](https://github.com/vinitu/ollama-usage-exporter) | Ollama cloud (ollama.com) |

## Metrics

Every series carries four base labels: `job`, `instance`, `provider` (for example `ollama`) and
`account` (from `ACCOUNT_LABEL`). The other labels are listed per metric; a label is left out when
the provider does not report it.

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `llm_limit_used_ratio` | gauge | `limit`, `window`, `scope` | Used share of a provider limit, 0 to 1 (above 1 when the provider allows overage) |
| `llm_limit_reset_timestamp_seconds` | gauge | `limit`, `window`, `scope` | When the limit window resets, unix seconds |
| `llm_limit_quota` | gauge | `limit`, `window`, `scope` | Size of a counted quota (requests, interactions) in its window |
| `llm_limit_remaining` | gauge | `limit`, `window`, `scope` | What is left of a counted quota in its window |
| `llm_limit_unlimited` | gauge | `limit`, `window`, `scope` | 1 when the provider reports the limit as unlimited, else 0 |
| `llm_limit_overage` | gauge | `limit`, `window`, `scope` | Units used beyond the quota in the current window |
| `llm_spend_usd` | gauge | `window`, `project`, `consumer`, `api_key`, `model` | Money spent in the current window, USD |
| `llm_spend_limit_usd` | gauge | `window`, `kind` | Spend limit set at the provider for the window, USD |
| `llm_budget_usd` | gauge | `window`, `scope` | Own budget for the window, USD, from `BUDGET_USD` |
| `llm_balance_usd` | gauge | `kind` | Remaining prepaid balance or credits, USD |
| `llm_balance_cny` | gauge | `kind` | Remaining prepaid balance or credits, CNY |
| `llm_tokens_total` | counter | `project`, `consumer`, `api_key`, `model`, `token_type` | Tokens since the start of the calendar month (UTC); resets on the 1st |
| `llm_requests_total` | counter | `project`, `consumer`, `api_key`, `model` | Requests since the start of the calendar month (UTC); resets on the 1st |
| `llm_usage_share_ratio` | gauge | `window`, `surface` | Share of a window's usage that went to one surface (app, client), 0 to 1 |
| `llm_plan_info` | gauge | `plan`, `tier` | Always 1; the labels name the plan the provider reports |
| `llm_exporter_success` | gauge | `source` | 1 when the source was read in this run, 0 when it failed |
| `llm_exporter_last_success_timestamp_seconds` | gauge | `source` | When the source was last read successfully. Sent only on success |
| `llm_exporter_duration_seconds` | gauge | | How long the run took to read all sources |

### Label values

| Label | Values |
|---|---|
| `window` | `session` (a rolling window of a few hours), `day`, `week`, `month`. They name the kind of period, not its length: not every provider documents how long a session is |
| `limit` | The provider's own name for the limit, for example `session`, `weekly`, `premium_interactions` |
| `scope` | What a scoped limit applies to, for example a model name. Absent for a limit on the whole account |
| `token_type` | `input` (uncached input only), `cached_input`, `cache_write`, `output`, `input_audio`, `output_audio`. They do not overlap, so their sum is the total |
| `consumer` | The application behind an API key: the key name without its date suffix, so a rotated key keeps its graphs |
| `api_key` | The key's name at the provider, never its value |
| `kind` | Which pot a balance or a spend limit is: `purchased`, `included`, `granted`, `topped_up`, `total`, `extra_usage` |

Money is never converted. A value in USD goes to a `_usd` metric, a value in CNY to a `_cny` one.

### Month-to-date counters

`llm_tokens_total` and `llm_requests_total` count from the first day of the month (UTC) and drop to
zero on the 1st. Prometheus treats the drop as a counter reset, so `increase()` and `rate()` work:

```promql
sum by (provider, model) (increase(llm_requests_total[1d]))
```

### Pushed series have no stale markers

Every sample is stamped with the push time, and Prometheus writes no stale marker for a pushed
series. A plain query returns the value for 5 minutes after a push and then nothing. In dashboards
and alerts, always wrap the metric in `last_over_time` with a window longer than the schedule:

```promql
last_over_time(llm_limit_used_ratio[30m]) > 0.8
```

## Configuration

Every exporter reads these variables, plus its own (the provider key, a base URL). Nothing else is
read: there are no flags and no files.

| Variable | Required | Meaning |
|---|---|---|
| `METRICS_URL` | yes, unless `DRY_RUN` | The remote_write endpoint, `http` or `https`, with no login inside the URL |
| `METRICS_USER`, `METRICS_PASSWORD` | no | Basic auth for the receiver. Refused over plain `http`, except to `localhost` |
| `ACCOUNT_LABEL` | no | Value of the `account` label. Default `default` |
| `INSTANCE_LABEL` | no | Value of the `instance` label. Default: the account label |
| `JOB_LABEL` | no | Value of the `job` label. Default `<provider>-usage-exporter` |
| `BUDGET_USD` | no | Your own monthly budget. Sent as `llm_budget_usd{window="month",scope="account"}` |
| `DRY_RUN` | no | `1` reads the provider, builds the payload, decodes it back, prints the series and sends nothing |

Exit codes:

| Code | Meaning |
|---|---|
| `0` | Every source was read and the series reached the receiver |
| `1` | A source failed, or the receiver refused the data. The series of the sources that worked are still pushed, with `llm_exporter_success 0` for the failed one |
| `2` | The configuration is wrong. Nothing was read or sent |

Secrets are never printed. A value read as a secret is replaced by `[redacted]` in every message,
and HTTP errors name the method, the path and the status only. Requests that carry a key never
follow a redirect.

## Writing an exporter

```go
package main

import (
	"context"
	"net/http"

	kit "github.com/vinitu/llm-usage-kit"
)

// version is set at build time: -ldflags "-X main.version=v1.2.3".
var version = ""

func main() {
	kit.Main(kit.Exporter{
		Provider: "example",
		Version:  kit.BuildVersion(version),
		Setup: func(env kit.Env, client *kit.HTTP) ([]kit.Source, error) {
			key, err := env.Secret("EXAMPLE_API_KEY")
			if err != nil {
				return nil, err
			}
			base, err := env.URL("EXAMPLE_BASE_URL", "https://api.example.com")
			if err != nil {
				return nil, err
			}
			auth := http.Header{"Authorization": {"Bearer " + key}}
			return []kit.Source{{
				Name: "limits",
				Collect: func(ctx context.Context, b *kit.Batch) error {
					var r struct{ UsedPercent float64 `json:"used_percent"` }
					if err := client.GetJSON(ctx, base+"/v1/limits", auth, &r); err != nil {
						return err
					}
					b.LimitUsed("weekly", kit.WindowWeek, "", r.UsedPercent/100)
					return nil
				},
			}}, nil
		},
	})
}
```

### Testing an exporter

Package `kittest` runs an exporter in a dry run, with a fixed clock and an environment given as a
map, and hands the series back. Nothing is read from the process environment and nothing is sent.

```go
func TestLimits(t *testing.T) {
	srv := httptest.NewServer(fakeProvider(t)) // serves fixtures from testdata/
	defer srv.Close()

	res := kittest.Run(t, exporter, map[string]string{
		"EXAMPLE_API_KEY":  "test-key",
		"EXAMPLE_BASE_URL": srv.URL,
	}, kittest.Client(srv.Client()))

	res.WantCode(t, kit.ExitOK)
	res.WantNoSecret(t, "test-key")
	res.Want(t, 0.28, kit.MetricLimitUsedRatio, "limit", "weekly", "window", "week")
	res.WantNone(t, kit.MetricSpendUSD)
}
```

`Want` names a series by its metric and its own labels; the base labels (`job`, `instance`,
`provider`, `account`) are left out. To test the code that maps an answer to series without any
HTTP, write into `kittest.NewBatch()` and assert on it the same way.

A new metric or label is a change to this module first (`schema.go`, this README and the tests
together), then a new release, then a version bump in the exporters.

## Development

```bash
make test    # go vet and the tests with the race detector
make cover   # the same tests, failing under 100% statement coverage (what CI runs)
make lint    # golangci-lint, the version CI uses
```

## Releases

Every merge to `main` is tagged and released by `vinitu/github-workflows`. The branch prefix sets
the bump: `major/` for major, `feature/` or `features/` for minor, anything else for patch. Never
push a tag by hand. The workflows need the `GHA_RELEASE_TOKEN` secret (a personal access token: a
merge made with the built-in token would not start the release workflow).

Exporters depend on a tagged version (`go get github.com/vinitu/llm-usage-kit@vX.Y.Z`).

## License

MIT
