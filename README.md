# booeluo

A modular, event-driven semantic Booru engine written in Go.

booeluo is designed to organize a personal illustration collection and explore visual and semantic relationships through image embeddings, AI observations, and a knowledge graph. Moebooru owns the collection; the processing engine owns the derived understanding.

> Status: Early development. The architecture below is proposed, not yet implemented or validated.

## Architecture

```mermaid
flowchart TD
    UI["Custom Web UI (Future)"] --> API["Processing API (REST / SSE)"]
    subgraph Engine["Go Processing Engine"]
        SUP["Process Supervisor"]
        API
        SCH["Scheduler"]
        OUT["Outbox Publisher"]
        W["Independent Worker Processes"]
        WD["Integrity Watchdog"]
        SUP -. lifecycle .-> API
        SUP -. lifecycle .-> SCH
        SUP -. lifecycle .-> OUT
        SUP -. lifecycle .-> W
        SUP -. lifecycle .-> WD
    end
    API --> ST["Durable Upload Staging"]
    API --> DB[("Processing PostgreSQL + pgvector")]
    SCH <--> DB
    DB --> OUT
    OUT --> N["NATS JetStream"]
    N --> W
    ST --> W
    W --> B["Moebooru"]
    W --> E["Embedding Provider"]
    W --> V["Vision Recognition Provider"]
    W --> DB
    B --> BDB[("Booru PostgreSQL")]
    B --> IMG[("Image Storage Volume")]
    WD -->|Read-only checks| B
    WD -->|Read-only checks| IMG
    WD --> DB
```

## Design Principles

- Fishbone-style modular architecture: a stable core with cohesive, independently configurable modules and replaceable adapters.
- Real OS-level worker processes supervised by a Go process supervisor.
- Durable jobs, transactional outbox, at-least-once delivery, and idempotent processing.
- Separate data ownership for Booru originals and processing-derived data.
- Independent embedding and vision providers, with versioned profiles and provenance.
- Integrity reconciliation that distinguishes missing files, corruption, confirmed deletion, and storage outages.

## Development Roadmap

1. Process supervisor and deterministic mock workers.
2. Durable jobs, JetStream, REST API, and SSE status updates.
3. AI provider adapters and Moebooru integration.
4. Integrity reconciliation, vector search, and knowledge graph.
5. Custom web interface.

## Branches

- `main`: Default branch for stable baseline and reviewed changes.
- `dev`: Active development and integration.
