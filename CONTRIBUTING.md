# Contributing to booeluo

## Development setup

Use the Go version specified in [go.mod](go.mod). For frontend development, use Node.js and pnpm as described in [docs/ui-development.md](docs/ui-development.md).

```bash
make fmt-check vet test build
make test-race
make compose-config
make web-install
make web-test web-build
```

Integration and acceptance tests require disposable infrastructure. Follow [docs/testing.md](docs/testing.md); never run tests against a real image collection, database or message broker.

## Branches

Development changes are integrated into `dev`; `main` contains reviewed release baselines (currently alpha, not a production-stable release). User-facing installation instructions target `main`.

## Documentation

All repository Markdown files are written in English, including README files, user guides, architecture decisions, handoffs and agent instructions. Keep the project README welcoming and focused on users. Put complete installation procedures and operational details in the relevant files under `docs/`.

Use clear steps, explicit prerequisites, copyable commands and expected results. Keep the installation guide focused on operator choices and commands; omit unchanged defaults and move exhaustive keys, enum values and advanced examples to the configuration reference. Use `vi` for terminal editing examples. Put upload, processing and search examples in `docs/started.md`, browser setup in the UI guide, daily maintenance in Operations, and developer test commands in Testing. Preserve historical test evidence and clearly identify deployment limitations that have not been verified.

## Security

Do not commit credentials or personal images. Report security issues as described in [docs/security.md](docs/security.md#reporting-issues).
