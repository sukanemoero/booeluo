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

booeluo is under active development. Permanent storage and the basic processing pipeline run without any AI account. AI is optional. Configure one or more providers, choose models and set a spending cap; the library also works without AI. New eligible semantic work inherits [automatic additive tag writeback](docs/writeback.md), with a durable administrator switch and a per-upload opt-out. Actual sending requires verified guard v2; full live acceptance of this revision is pending.

## Getting started

On a Linux computer with Podman or Docker, follow the [installation guide](docs/installation.md). It covers local settings, database and message services, AI providers, permanent storage and service verification. Then follow [Getting Started](docs/started.md) to upload your first image, monitor processing and search your collection. The browser interface can be added separately.

Already installed? See [daily operations](docs/operations.md#daily-operations-step-by-step) to start, stop or maintain your library. For custom ports and connections, see [configuration](docs/configuration.md#where-to-change-settings). To turn on AI, configure [AI providers](docs/installation.md#ai-providers) and follow [AI services](docs/operations.md#ai-services) for an existing library; every provider, model and budget setting is in the [AI reference](docs/configuration.md#ai-providers).

## Documentation

| Guide | What you will find |
|---|---|
| [Installation](docs/installation.md) | Configure, install and verify the complete stack |
| [Getting Started](docs/started.md) | Upload images, follow processing, view results and search |
| [Web UI](docs/ui-development.md#local-web-ui-step-by-step) | Optional browser interface and frontend development |
| [Configuration](docs/configuration.md) | Customize settings, connections, ports, credentials and optional AI providers |
| [Moebooru](docs/booru.md) | Set up and manage permanent image storage |
| [Operations](docs/operations.md) | Start, stop, maintain, back up and restore your collection |
| [Security](docs/security.md) | Understand exposure, credentials and image privacy |
| [Architecture](docs/architecture.md) | Learn how the system works |
| [API reference](api/openapi.yaml) | Integrate with booeluo using its HTTP API |

## Technology

booeluo uses Go for its processing services, PostgreSQL with pgvector for application data and vector search, NATS JetStream for background work, and React with TypeScript for its web interface. Moebooru stores the original images and native metadata separately.

## Contributing

See [Contributing](CONTRIBUTING.md) for development setup and [Testing](docs/testing.md) for the test suites. Known deployment limitations and verification results are documented in [Acceptance](docs/acceptance.md).

For the upgrade procedure and writeback controls, see [Automatic tag writeback](docs/writeback.md).

## Deployment compatibility

Use either Docker or rootless Podman with the same Makefile and Compose model. See [Installation](docs/installation.md) and [SELinux and recovery](docs/operations.md#selinux). The deployment compatibility candidate adds validation and recovery, not a claim of completed cross-engine acceptance.
