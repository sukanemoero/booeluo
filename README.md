# booeluo

A self-hosted image library with automated processing and AI-assisted discovery.

Keep your illustrations in a private collection, organize them with tags, and explore relationships between images. booeluo combines the familiar image-board experience of [Moebooru](https://github.com/moebooru/moebooru) with a Go processing backend and a React web interface.

## Features

- **Your own image library.** Store original images in a self-hosted Moebooru instance, with upload validation, duplicate detection and storage verification.
- **Background processing.** Upload images and follow the progress of processing jobs, without keeping the browser open.
- **Image analysis.** Extract image attributes, generate descriptions and embeddings, and identify regions using configured AI providers.
- **Explore your collection.** Search by image or text, compare related illustrations, and explore semantic relationships.
- **Private by design.** Keep the library on your own server. External image analysis requires explicit transfer approval.
- **Browser interface.** Browse the library, manage uploads, explore analysis results and monitor processing.

booeluo is under active development. Permanent storage and the basic processing pipeline can run without an AI subscription. The web interface and real AI providers require additional setup; automatic tag writeback is currently disabled.

## Getting started

On a Linux computer with Podman or Docker, follow the [installation guide](docs/installation.md). It includes ready-to-copy settings, permanent storage, the browser interface and your first upload. No AI account or developer test suite is required.

Already installed? See [daily operations](docs/operations.md#daily-operations-step-by-step) to start, stop or maintain your library. For custom ports, connections and optional AI configuration, see [configuration](docs/configuration.md#where-to-change-settings).

## Documentation

| Guide | What you will find |
|---|---|
| [Installation](docs/installation.md) | Install booeluo from scratch and upload your first image |
| [Web UI](docs/ui-development.md#local-web-ui-step-by-step) | Set up the browser interface and sign in |
| [Configuration](docs/configuration.md) | Customize settings, connections, ports and credentials |
| [Moebooru](docs/booru.md) | Set up and manage permanent image storage |
| [Operations](docs/operations.md) | Start, stop, maintain, back up and restore your collection |
| [Security](docs/security.md) | Understand exposure, credentials and image privacy |
| [Architecture](docs/architecture.md) | Learn how the system works |
| [API reference](api/openapi.yaml) | Integrate with booeluo using its HTTP API |

## Technology

booeluo uses Go for its processing services, PostgreSQL with pgvector for application data and vector search, NATS JetStream for background work, and React with TypeScript for its web interface. Moebooru stores the original images and native metadata separately.

## Contributing

See [Contributing](CONTRIBUTING.md) for development setup and [Testing](docs/testing.md) for the test suites. Known deployment limitations and verification results are documented in [Acceptance](docs/acceptance.md).
