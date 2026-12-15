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
| `batch.go` | `Batch` and its typed methods, label cleaning, the text format |
| `remotewrite.go` | Hand-written protobuf `WriteRequest` encoder and a literal-only snappy encoder, plus their decoders for `DRY_RUN` |
| `config.go` | The shared environment variables, and `Env` for the exporter's own ones |
| `http.go` | `HTTP.GetJSON` for provider calls (no redirects, status-only errors), time helpers |
| `run.go` | `Main` / `Run`: sources, health series, push or dry run, exit codes |
| `kit_test.go` | Offline tests, with a reference snappy and protobuf decoder that shares no code with the encoder |

## How to test

```bash
make test   # go vet + go test -race
make lint   # golangci-lint v2.14.0, as in CI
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
- **No private data in the repository.** Fixtures use invented names and numbers.
- **Configuration is environment only.** The shared variables are listed in the README; change
  both together.
- Keep the workflows small. Every CI minute counts.
- **Releases are automatic; never push a tag by hand.** The merge of a pull request tags and
  releases through `vinitu/github-workflows`, pinned by tag (`@vX.Y.Z`, never `@main`). The branch
  prefix sets the bump (`major/`; `feature/` or `features/` for minor; anything else patch), so pick
  the branch name before opening the pull request. Merging and tagging use the `GHA_RELEASE_TOKEN`
  secret.
