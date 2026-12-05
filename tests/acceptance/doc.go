// Package acceptance holds the release acceptance tests of booeluo
// processing. Everything is in _test.go files and every test is gated by an
// environment variable, so `go test ./...` skips them:
//
//   - stack_test.go (BOOELUO_ACC_STACK=1): drives a running Compose stack
//     started by tests/acceptance/stack.sh (normal or isolated mode): fixture
//     job and staged upload over HTTP, REST and SSE observation, vector
//     determinism checked against the database.
//   - faults_test.go (BOOELUO_TEST_ACCEPTANCE=1): builds the role binaries and
//     runs them as real processes against dedicated, disposable PostgreSQL
//     and NATS containers (tests/acceptance/faults.sh), injecting process
//     crashes, lost responses and acknowledgements, infrastructure outages
//     and graceful shutdowns, and checking the durable invariants.
//
// See docs/testing.md and docs/acceptance.md.
package acceptance
