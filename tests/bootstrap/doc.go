// Package bootstrap tests the local infrastructure bootstrap (`make bootstrap`,
// `make bootstrap-plan`, deploy/bootstrap.sh) and the topologies it renders
// from deploy/compose.yaml. Everything is in _test.go files:
//
//   - topology_test.go: runs the Makefile targets and the script against the
//     real `compose config` of the container engine (BOOELUO_BOOTSTRAP_TEST_ENGINE,
//     default podman; skipped when its compose command is unavailable) and a
//     fake engine that records `up`/`down` calls and simulates volumes, so
//     no container, volume or network is created. Covers all six
//     POSTGRES_INSTANCES x NATS_INSTANCES topologies, invalid counts,
//     precedence, external-target refusals, state/volume drift refusal,
//     idempotent reruns (temporary state file and secrets directory) and
//     the per-role environment pass-through.
//   - live_test.go (BOOELUO_BOOTSTRAP_LIVE=1): runs `make bootstrap` for real
//     in a disposable Compose project (BOOELUO_BOOTSTRAP_LIVE_PROJECT,
//     loopback ports from BOOELUO_BOOTSTRAP_LIVE_PORT_BASE), checks health,
//     idempotency and count-change refusal, and removes the project with its
//     volumes afterwards.
//
// See docs/operations.md#bootstrap.
package bootstrap
