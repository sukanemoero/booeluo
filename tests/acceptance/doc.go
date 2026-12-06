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
//   - storage_harness_test.go, storage_faults_test.go and
//     storage_metadata_test.go (BOOELUO_TEST_STORAGE_ACCEPTANCE=1 together
//     with BOOELUO_TEST_ACCEPTANCE=1, both set by tests/acceptance/storage.sh,
//     `make test-storage-acceptance`): the P1 storage fault matrix. The P0
//     role binaries plus worker-ingestion and worker-metadata run as real
//     processes against disposable PostgreSQL and NATS containers and a
//     disposable pinned Moebooru behind an in-test Booru fault proxy; see
//     tests/acceptance/STORAGE.md. With only BOOELUO_TEST_ACCEPTANCE=1
//     (`make test-acceptance`) every TestAccStorage* test skips.
//
// See docs/testing.md, docs/acceptance.md and tests/acceptance/STORAGE.md.
package acceptance
