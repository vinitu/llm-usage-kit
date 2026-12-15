# AGENTS.md

A guide for people and coding agents who work on this repository.

## What this is

`llm-usage-kit` is the shared Go module of the `*-usage-exporter` family (one repository per AI
provider). It owns the metric schema, the `Batch` that writes series, the `remote_write` push, the
configuration from the environment and the exit codes. An exporter only reads its provider and
calls the `Batch` methods.

## Layout

| Path | What it is |
|---|---|
| `schema.go` | Metric names, label names, label values (`Window`, `TokenType`, `Currency`) and the `Metrics` table |
| `series.go` | `Label`, `Series`, the text format, label cleaning, base labels |
| `batch.go` | `Batch` and its typed methods: the only way an exporter writes a series |
| `config.go` | The shared environment variables (`METRICS_URL`, labels, `DRY_RUN`, `BUDGET_USD`) |
| `env.go` | `Env`: how an exporter reads its own variables; `Secret` puts a value on the redaction list |
| `http.go` | `HTTP.GetJSON` for provider calls (no redirects, status-only errors) |
| `time.go` | `ParseTime`, `MonthStart` |
| `run.go` | `Main` / `Run`: sources, health series, dry run, exit codes, the redacting logger |
| `push.go` | The remote_write POST |
| `version.go` | `BuildVersion` for exporters, and the module's own version for the User-Agent |
| `internal/remotewrite/` | The wire format: a hand-written protobuf `WriteRequest` and a literal-only snappy block, with decoders for `DRY_RUN` |
| `internal/reftest/` | An independent reader of remote_write bodies, imported by tests only; it shares no code with the encoder |
| `kittest/` | Public test helpers for exporters: run one in a dry run with a fixed clock and assert its series |
| `scripts/cover.sh` | The coverage gate of `make cover` and CI |

Every source file has its tests beside it (`batch.go` and `batch_test.go`).

## How to test

```bash
make test    # go vet + go test -race
make cover   # the same tests, failing under 100% statement coverage (what CI runs)
make lint    # golangci-lint v2.14.0, as in CI
```

The tests are offline: provider and receiver are `httptest` servers.

## Rules

- **Standard library only.** No third-party module in `go.mod`, in the code or in the tests.
- **One schema.** A metric, a label or a label value exists only if `schema.go` names it. Adding
  one changes `schema.go`, the README table and the tests in the same pull request;
  `TestReadmeListsTheSchema` fails when they disagree. Renaming or removing one is a breaking change
  for every dashboard: use a `major/` branch and say so in the pull request.
- **Never print or log a credential.** Values read with `Env.Secret` and `METRICS_PASSWORD` are
  redacted from every message. HTTP errors carry the method, the path and the status only: never
  the query, a header or the body. Requests that carry a key never follow a redirect.
- **Every statement is tested.** CI fails under 100% statement coverage. A branch that cannot be
  reached is dead code: remove it instead of excusing it. Test a failure by causing it (a closed
  server, a cut answer, a writer that fails), not by skipping it.
- **A new source file comes with its `_test.go`.** Helpers that only tests need live in
  `internal/reftest` or `kittest`, never in the production files.
- **No private data in the repository.** Fixtures use invented names and numbers.
- **Configuration is environment only.** The shared variables are listed in the README; change
  both together.
- Keep the workflows small. Every CI minute counts.
- **Releases are automatic; never push a tag by hand.** The merge of a pull request tags and
  releases through `vinitu/github-workflows`, pinned by tag (`@vX.Y.Z`, never `@main`). The branch
  prefix sets the bump (`major/`; `feature/` or `features/` for minor; anything else patch), so pick
  the branch name before opening the pull request. Merging and tagging use the `GHA_RELEASE_TOKEN`
  secret.
