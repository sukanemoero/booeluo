# ADR 0002: One resolver for version-2 deployment settings

Version 2 has one operator-edited YAML document. `booeluoctl config`,
`validate`, and `plan` all call `internal/core/rootconfig.Load`. The
document requires `version: 2`. Its runtime sections are decoded strictly
against the existing role schema; the unversioned, role-specific startup
path remains available to existing installations.

An optional sibling `.env` is parsed as data. CLI overrides take precedence
over recognized process variables, then dotenv, YAML, and defaults. Reported
settings include the winning source. Credential values and arbitrary runtime
settings do not appear in this output. Relative configuration paths are
anchored to the selected YAML directory. External database provisioning
defaults to verification; sharing a server does not grant provisioning
credentials or combine the two databases.

## Try the read-only commands

From the repository root, with the Go version from `go.mod`:

```sh
make booeluoctl
make validate CONFIG=configs/booeluo.v2.example.yaml
make plan CONFIG=configs/booeluo.v2.example.yaml
bin/booeluoctl config --config configs/booeluo.v2.example.yaml --server-port 8090
```

These commands do not pull images, provision resources, read model-key
files, or authorize spending. The plan describes a desired topology; it does
not report readiness or prove that resources are fresh. The legacy bootstrap
still uses its own deployment inputs. A full version-2 apply, role wiring,
and migration must be verified before this file is used for installation.
