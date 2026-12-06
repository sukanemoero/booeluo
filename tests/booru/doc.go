// Package booru tests the Moebooru deployment (P1 B2): deploy/compose.booru.yaml,
// deploy/moebooru/ (Containerfile, entrypoint, native configuration, signup
// guard, account and provisioning tasks, booru.mk). Everything is in
// _test.go files:
//
//   - render_test.go: renders the Compose overlay with the real
//     `compose config` of the container engine (BOOELUO_BOORU_TEST_ENGINE,
//     default podman; skipped when unavailable) and runs the booru.mk plan,
//     secrets and refusal paths with placeholder directories. Nothing is
//     started or built. Covers opt-in profiles, secret and environment
//     scoping (no Booru secret or BOOELUO_BOORU_* variable reaches a
//     Processing role), internal-only exposure and the loopback publish
//     overlay, hardening/limits/readiness, add-only secrets and the
//     pinning rules of the Containerfile.
//   - live_test.go (BOOELUO_BOORU_LIVE=1): checks a running, disposable
//     deployment (BOOELUO_BOORU_LIVE_PROJECT=booeluo-...; see the variables
//     in live_test.go): the signup guard with valid CSRF/session requests
//     and database user counts, login, authenticated API uploads (PNG and an
//     EXIF/comment JPEG), duplicate 423, md5/id lookups, original readback
//     hashes, tag edits, runtime-role DDL refusal and the absence of Booru
//     secrets/variables in the project's Processing containers. It never
//     creates or removes containers itself.
//
// See docs/booru.md.
package booru
