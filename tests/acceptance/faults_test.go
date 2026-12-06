package acceptance

// Fault-injection scenarios against the real role binaries (see
// harness_test.go for the inputs). Each scenario uses its own database and a
// freshly provisioned JetStream topology; scenarios run one at a time.
// Faults are injected deterministically: a fault gate (advisory-lock trigger)
// holds a role's transaction at a known statement, a TCP proxy loses
// acknowledgements or responses, and containers are stopped and started.
// Assertions read durable state (PostgreSQL, JetStream), not timing.

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// idle waits longer than the worker drain deadline (3s) before work is
// submitted (regression guard for a drain timer started at startup).
func idle() { time.Sleep(4 * time.Second) }

func (s *stack) fixtureBytes() []byte {
	s.t.Helper()
	b, err := os.ReadFile(filepath.Join(s.fixtures, "images", "gradient-4x4.ppm"))
	must(s.t, err)
	return b
}

func (s *stack) submit(key string) jobView {
	s.t.Helper()
	r := s.client.submitFixture(key, "images/gradient-4x4.ppm")
	if r.code != 202 {
		s.t.Fatalf("submit %s = %d %s", key, r.code, r.body)
	}
	return parseJob(s.t, r)
}

func (s *stack) succeeded(id string) jobView {
	s.t.Helper()
	j := s.client.waitJob(id, 3*time.Minute)
	if j.State != "succeeded" || !j.Result.Available {
		s.t.Fatalf("job %s = %+v (events %v)", id, j, s.eventTypes(id))
	}
	return j
}

// Core path with real processes: fixture job and staged upload, SSE, vector
// determinism, after the roles idled past the drain deadline.
func TestAccProcessesHappyPath(t *testing.T) {
	s := newStack(t, stackOptions{})
	s.up()
	idle()
	j := s.submit("happy-1")
	evs := s.client.followSSE(j.ID, 0, time.Minute)
	if evs[0].event != "job.accepted" || !slices.ContainsFunc(evs, func(e sseEvent) bool { return e.event == "step.succeeded" }) {
		t.Fatalf("events %+v", evs)
	}
	j = s.succeeded(j.ID)
	assertVector(t, s.pool, j.Asset.ID, s.fixtureBytes())
	img := ppmImage(1)
	r := s.client.upload("happy-up", "image/x-portable-pixmap", img)
	if r.code != 202 {
		t.Fatalf("upload = %d %s", r.code, r.body)
	}
	u := s.succeeded(parseJob(t, r).ID)
	assertVector(t, s.pool, u.Asset.ID, img)
}

// Fault: API crashes before the acceptance commit.
// Invariant: no 202; a replay of the request creates the job exactly once.
func TestAccAPICrashBeforeCommit(t *testing.T) {
	s := newStack(t, stackOptions{})
	s.up()
	g := s.installGate("acc_gate_jobs", "jobs", "BEFORE INSERT", "true", "booeluo-api")
	type res struct {
		r   response
		err error
	}
	done := make(chan res, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		r, err := s.client.try(ctx, "POST", "/v1/jobs", s.tokens[0], "application/json",
			[]byte(`{"source_key":"images/gradient-4x4.ppm"}`), map[string]string{"Idempotency-Key": "crash-before"})
		done <- res{r, err}
	}()
	g.waitBlocked(20 * time.Second)
	s.crash("api")
	out := <-done
	if out.err == nil {
		t.Fatalf("client received %d %s from a crashed api", out.r.code, out.r.body)
	}
	if n := s.count("SELECT count(*) FROM jobs"); n != 0 {
		t.Fatalf("%d jobs persisted after a crash before commit", n)
	}
	g.release()
	s.start("api")
	s.waitReady("api")
	j := s.submit("crash-before") // first durable acceptance: 202
	s.succeeded(j.ID)
	if n := s.count("SELECT count(*) FROM jobs"); n != 1 {
		t.Fatalf("jobs = %d", n)
	}
}

// Fault: API crashes after the acceptance commit, before the client got the
// response (the response is dropped by a proxy, then the api is killed).
// Invariant: replaying the request returns the same job.
func TestAccAPICrashAfterCommit(t *testing.T) {
	s := newStack(t, stackOptions{})
	s.up()
	p := newProxy(t, s.apiAddr)
	p.setMode(proxyDropResponses)
	pc := newAPIClient(t, "http://"+p.addr(), s.tokens[0], s.tokens[1])
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		r, err := pc.try(ctx, "POST", "/v1/jobs", s.tokens[0], "application/json",
			[]byte(`{"source_key":"images/gradient-4x4.ppm"}`), map[string]string{"Idempotency-Key": "crash-after"})
		if err == nil {
			err = fmt.Errorf("unexpected response %d", r.code)
			done <- err
			return
		}
		done <- nil
	}()
	waitFor(t, "accepted job committed", 20*time.Second, func() bool { return s.count("SELECT count(*) FROM jobs") == 1 })
	s.kill("api")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var committed string
	s.queryRow("SELECT id::text FROM jobs", nil, &committed)
	s.start("api")
	s.waitReady("api")
	r := s.client.submitFixture("crash-after", "images/gradient-4x4.ppm")
	if r.code != 200 || parseJob(t, r).ID != committed {
		t.Fatalf("replay = %d %s, want 200 with job %s", r.code, r.body, committed)
	}
	s.succeeded(committed)
	if n := s.count("SELECT count(*) FROM jobs"); n != 1 {
		t.Fatalf("jobs = %d", n)
	}
}

// Fault: coordinator crashes inside the scheduling transaction (after the
// step update, at the dispatch outbox insert).
// Invariant: step and outbox roll back together; after restart the step is
// scheduled exactly once.
func TestAccCoordinatorCrashDuringScheduling(t *testing.T) {
	s := newStack(t, stackOptions{})
	s.up()
	g := s.installGate("acc_gate_outbox", "outbox", "BEFORE INSERT", "true", "booeluo-coordinator")
	j := s.submit("coord-crash")
	g.waitBlocked(20 * time.Second)
	s.crash("coordinator")
	if st, _, _ := s.stepState(j.ID); st != "pending" {
		t.Fatalf("step %s after rollback, want pending", st)
	}
	if n := s.count("SELECT count(*) FROM outbox WHERE job_id = $1", j.ID); n != 0 {
		t.Fatalf("outbox rows = %d after rollback", n)
	}
	g.release()
	s.start("coordinator")
	s.succeeded(j.ID)
	var gen int
	s.queryRow("SELECT dispatch_generation FROM job_steps WHERE job_id = $1", []any{j.ID}, &gen)
	if n := s.count("SELECT count(*) FROM outbox WHERE job_id = $1", j.ID); n != 1 || gen != 1 {
		t.Fatalf("outbox rows = %d, dispatch generation = %d; want 1 and 1", n, gen)
	}
	if n := s.count("SELECT count(*) FROM job_steps WHERE job_id = $1", j.ID); n != 1 {
		t.Fatalf("steps = %d", n)
	}
}

// commitGate holds the worker's result commit (the step update to
// succeeded) open.
func (s *stack) commitGate() *gate {
	return s.installGate("acc_gate_commit", "job_steps", "BEFORE UPDATE", "NEW.state = 'succeeded'", "booeluo-worker-embedding")
}

// Fault: worker killed (SIGKILL) after the claim, before the result commit.
// Invariant: the lease expires, the coordinator reclaims it and a new attempt
// completes; one effective result.
func TestAccWorkerCrashAfterClaim(t *testing.T) {
	s := newStack(t, stackOptions{})
	s.up()
	g := s.commitGate()
	j := s.submit("worker-claim")
	g.waitBlocked(30 * time.Second)
	if st, attempt, _ := s.stepState(j.ID); st != "running" || attempt != 1 {
		t.Fatalf("step %s attempt %d, want running 1", st, attempt)
	}
	s.crash("worker-embedding")
	g.release()
	s.start("worker-embedding")
	j = s.succeeded(j.ID)
	_, attempt, _ := s.stepState(j.ID)
	ev := s.eventTypes(j.ID)
	t.Logf("events: %v", ev)
	if attempt != 2 || !slices.Contains(ev, "step.lease_expired") || countOf(ev, "step.succeeded") != 1 {
		t.Fatalf("attempt %d events %v", attempt, ev)
	}
	assertVector(t, s.pool, j.Asset.ID, s.fixtureBytes())
}

// Fault: worker killed after its result commit, before the broker ACK (the
// ACK is lost in a black-holed connection).
// Invariant: the broker redelivers, the new worker observes the committed
// outcome and acknowledges; no second result, no second attempt.
func TestAccWorkerCrashAfterCommitBeforeAck(t *testing.T) {
	s := newStack(t, stackOptions{})
	natsAddr := strings.TrimPrefix(os.Getenv("BOOELUO_ACC_NATS_URL"), "nats://")
	p := newProxy(t, natsAddr)
	s.extraEnv["worker-embedding"] = []string{"BOOELUO_NATS_URL=nats://" + p.addr()}
	s.up()
	g := s.commitGate()
	j := s.submit("worker-ack")
	g.waitBlocked(30 * time.Second)
	p.setMode(proxyBlackhole)
	g.release()
	waitFor(t, "result committed", 20*time.Second, func() bool { st, _, _ := s.stepState(j.ID); return st == "succeeded" })
	s.kill("worker-embedding")
	p.dropAll()
	if ci := s.consumerInfo(); ci.NumAckPending != 1 {
		t.Fatalf("ack pending = %d, want 1 (the ACK must not have reached the broker)", ci.NumAckPending)
	}
	s.start("worker-embedding")
	s.waitReady("worker-embedding")
	// AckWait is 60s: the unacknowledged delivery is redelivered and acked
	// as already done.
	waitFor(t, "redelivery acknowledged", 3*time.Minute, func() bool {
		ci := s.consumerInfo()
		return ci.NumAckPending == 0 && ci.Delivered.Consumer >= 2
	})
	_, attempt, _ := s.stepState(j.ID)
	ev := s.eventTypes(j.ID)
	if attempt != 1 || countOf(ev, "step.succeeded") != 1 || countOf(ev, "step.running") != 1 {
		t.Fatalf("attempt %d events %v", attempt, ev)
	}
	if n := s.count("SELECT count(*) FROM embeddings"); n != 1 {
		t.Fatalf("embeddings = %d", n)
	}
	s.succeeded(j.ID)
}

// Fault: outbox publisher killed after PubAck, before marking the row
// published.
// Invariant: the row is republished with the same message ID (deduplicated
// by the broker), one effective result.
func TestAccOutboxCrashAfterPubAck(t *testing.T) {
	s := newStack(t, stackOptions{})
	s.up()
	g := s.installGate("acc_gate_mark", "outbox", "BEFORE UPDATE", "NEW.status = 'published'", "booeluo-outbox")
	j := s.submit("outbox-crash")
	g.waitBlocked(20 * time.Second)
	if si := s.streamInfo(); si.State.LastSeq != 1 {
		t.Fatalf("stream last sequence = %d, want 1 (PubAck received)", si.State.LastSeq)
	}
	s.crash("outbox")
	var status string
	var claimed bool
	s.queryRow("SELECT status, claimed_by IS NOT NULL FROM outbox WHERE job_id = $1", []any{j.ID}, &status, &claimed)
	if status != "pending" || !claimed {
		t.Fatalf("outbox row %s (claimed %v) after crash, want pending and claimed", status, claimed)
	}
	killed := time.Now()
	g.release()
	s.start("outbox")
	s.succeeded(j.ID)
	waitFor(t, "row republished and marked", 60*time.Second, func() bool {
		return s.count("SELECT count(*) FROM outbox WHERE job_id = $1 AND status = 'published'", j.ID) == 1
	})
	t.Logf("row republished and marked %s after the crash (claim TTL 10s)", time.Since(killed).Round(100*time.Millisecond))
	if si := s.streamInfo(); si.State.LastSeq != 1 {
		t.Fatalf("stream last sequence = %d: republish was not deduplicated", si.State.LastSeq)
	}
	// The restarted publisher really published the row again and the
	// broker acknowledged it as a duplicate of the stored message: its
	// counters (logged at shutdown) show one publish, one duplicate.
	if code, _ := s.term("outbox", 25*time.Second); code != 0 {
		t.Fatalf("outbox exit %d", code)
	}
	stopped := s.logLine("outbox", `"msg":"outbox relay stopped"`)
	if !strings.Contains(stopped, `"published":1,`) || !strings.Contains(stopped, `"duplicates":1,`) {
		t.Fatalf("restarted outbox did not republish a duplicate: %s", stopped)
	}
	ev := s.eventTypes(j.ID)
	if countOf(ev, "step.succeeded") != 1 || s.count("SELECT count(*) FROM embeddings") != 1 {
		t.Fatalf("events %v", ev)
	}
}

// Fault: NATS stopped (container), then restarted.
// Invariant: the API keeps accepting and serving status; the outbox row stays
// pending with recorded attempts and backoff; after the restart it is
// published and the job completes without restarting any role.
func TestAccNATSOutage(t *testing.T) {
	c := containerControl(t, "nats")
	s := newStack(t, stackOptions{})
	s.up()
	idle()
	c.stop(t, c.nats)
	stopped := true
	t.Cleanup(func() {
		if stopped {
			c.start(t, c.nats)
		}
	})
	j := s.submit("nats-down")
	if got := s.client.job(j.ID); got.ID != j.ID {
		t.Fatal("status unreadable during broker outage")
	}
	waitFor(t, "failed publish attempts recorded", 60*time.Second, func() bool {
		return s.count(`SELECT count(*) FROM outbox WHERE job_id = $1 AND status = 'pending'
		  AND attempts >= 2 AND last_error IS NOT NULL`, j.ID) == 1
	})
	for _, r := range []string{"outbox", "worker-embedding"} {
		// Readiness is cached for a second (and the heartbeat keeps the
		// cache warm), so a report from just before the outage may still
		// be served: wait for the health check to fail.
		waitFor(t, r+" health check failing without NATS", 15*time.Second, func() bool { return s.healthcheck(r) != nil })
		s.waitReadyBody(r, 503, "nats", "jetstream")
	}
	if err := s.healthcheck("coordinator"); err != nil {
		t.Fatalf("coordinator (no NATS dependency) not ready: %v", err)
	}
	s.waitReadyBody("coordinator", 200)
	s.waitReadyBody("api", 200)
	s.assertLive("coordinator", "outbox", "worker-embedding")
	if err := s.healthcheck("api"); err != nil {
		t.Fatalf("api not ready during broker outage: %v", err)
	}
	s.alive("api", "coordinator", "outbox", "worker-embedding")
	c.start(t, c.nats)
	stopped = false
	s.succeeded(j.ID)
	s.alive("api", "coordinator", "outbox", "worker-embedding")
	for _, r := range []string{"outbox", "worker-embedding"} {
		s.waitReady(r)
		s.waitReadyBody(r, 200)
	}
}

// System health view (GET /v1/system/health, role heartbeats).
// Invariant: all four roles appear ready; with NATS stopped the outbox and
// worker instances are not ready naming exactly nats and jetstream while
// api and coordinator stay ready; after NATS returns everything is ready
// again; a killed role turns stale (and its role failing) until a new
// instance reports ready; a gracefully stopped role is shown as stopped.
func TestAccSystemHealth(t *testing.T) {
	c := containerControl(t, "nats")
	s := newStack(t, stackOptions{})
	s.up()
	s.client.waitSystem("all roles ready", 30*time.Second, systemView.allReady)

	c.stop(t, c.nats)
	stopped := true
	t.Cleanup(func() {
		if stopped {
			c.start(t, c.nats)
		}
	})
	v := s.client.waitSystem("outbox and worker failing nats/jetstream", 60*time.Second, func(v systemView) bool {
		for _, r := range []string{"outbox", "worker-embedding"} {
			x := v.role(r)
			if x.NotReady != 1 || len(x.Fresh) != 1 || strings.Join(x.Fresh[0], ",") != "nats,jetstream" {
				return false
			}
		}
		return true
	})
	for _, r := range []string{"api", "coordinator"} {
		if x := v.role(r); x.Ready != 1 || x.NotReady != 0 || x.Status != "ok" {
			t.Fatalf("%s during the NATS outage: %+v", r, x)
		}
	}
	if v.Status != "failing" || v.role("outbox").Status != "failing" {
		t.Fatalf("overall during the NATS outage: %+v", v)
	}
	c.start(t, c.nats)
	stopped = false
	s.client.waitSystem("recovered after NATS restart", 90*time.Second, systemView.allReady)

	// A killed coordinator stops writing: stale, role failing.
	s.kill("coordinator")
	s.client.waitSystem("killed coordinator stale", 30*time.Second, func(v systemView) bool {
		x := v.role("coordinator")
		return x.Stale == 1 && x.Ready == 0 && x.Status == "failing" && v.Status == "failing"
	})
	// A new instance makes the role ok again; the stale row stays listed.
	s.start("coordinator")
	s.waitReady("coordinator")
	s.client.waitSystem("restarted coordinator ready", 30*time.Second, func(v systemView) bool {
		x := v.role("coordinator")
		return x.Ready == 1 && x.Stale == 1 && v.Status == "ok"
	})
	// A graceful shutdown is recorded as stopped, not stale.
	if code, _ := s.term("worker-embedding", 30*time.Second); code != 0 {
		t.Fatalf("worker exit code %d", code)
	}
	s.client.waitSystem("stopped worker", 30*time.Second, func(v systemView) bool {
		x := v.role("worker-embedding")
		return x.Stopped == 1 && x.Stale == 0 && x.Ready == 0 && x.Status == "failing"
	})
	if n := s.count(`SELECT count(*) FROM service_heartbeats WHERE role = 'worker-embedding' AND status = 'stopped' AND stopped_at IS NOT NULL`); n != 1 {
		t.Fatalf("stopped worker rows = %d", n)
	}
	s.alive("api", "coordinator", "outbox")
}

// Fault: PostgreSQL stopped (container) while the worker commits a result.
// Invariant: no success is recorded or acknowledged; when the database
// returns, the roles recover without restart and the job completes once.
func TestAccPostgresOutageDuringCommit(t *testing.T) {
	c := containerControl(t, "pg")
	s := newStack(t, stackOptions{})
	s.up()
	g := s.commitGate()
	j := s.submit("pg-down")
	g.waitBlocked(30 * time.Second)
	c.stop(t, c.pg)
	stopped := true
	t.Cleanup(func() {
		if stopped {
			c.start(t, c.pg)
		}
	})
	time.Sleep(3 * time.Second)
	s.alive("api", "coordinator", "outbox", "worker-embedding")
	for _, r := range []string{"api", "coordinator", "outbox", "worker-embedding"} {
		if err := s.healthcheck(r); err == nil {
			t.Fatalf("%s ready without its database", r)
		}
	}
	s.waitReadyBody("api", 503, "postgres", "schema")
	s.waitReadyBody("coordinator", 503, "postgres", "schema")
	s.waitReadyBody("outbox", 503, "postgres", "schema")
	s.waitReadyBody("worker-embedding", 503, "postgres", "schema", "profile")
	s.assertLive("coordinator", "outbox", "worker-embedding")
	c.start(t, c.pg)
	stopped = false
	waitFor(t, "database back", 60*time.Second, func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return s.pool.Ping(ctx) == nil
	})
	if st, _, _ := s.stepState(j.ID); st == "succeeded" {
		t.Fatal("interrupted commit is visible as succeeded")
	}
	j = s.succeeded(j.ID)
	ev := s.eventTypes(j.ID)
	t.Logf("events: %v", ev)
	if countOf(ev, "step.succeeded") != 1 || s.count("SELECT count(*) FROM embeddings") != 1 {
		t.Fatalf("events %v", ev)
	}
	s.alive("api", "coordinator", "outbox", "worker-embedding")
	for _, r := range []string{"api", "coordinator", "outbox", "worker-embedding"} {
		s.waitReady(r)
		s.waitReadyBody(r, 200)
	}
}

// Fault: coordinator restart with work that needs recovery. The coordinator
// and the worker are both killed while an attempt is in flight; the lease
// expires while no coordinator runs (nothing progresses), and the restarted
// coordinator recovers from durable state alone: expired lease reclaimed,
// retry scheduled and dispatched when due.
func TestAccCoordinatorRestartRecoversDueWork(t *testing.T) {
	s := newStack(t, stackOptions{})
	s.up()
	g := s.commitGate()
	j := s.submit("coord-restart")
	g.waitBlocked(30 * time.Second)
	s.crash("coordinator")
	s.crash("worker-embedding")
	g.release()
	waitFor(t, "lease expired (database time)", 30*time.Second, func() bool {
		_, _, expired := s.stepState(j.ID)
		return expired
	})
	s.start("worker-embedding")
	s.waitReady("worker-embedding")
	time.Sleep(3 * time.Second)
	if st, attempt, expired := s.stepState(j.ID); st != "running" || attempt != 1 || !expired {
		t.Fatalf("without a coordinator: step %s attempt %d expired %v; want running 1 true", st, attempt, expired)
	}
	s.start("coordinator")
	j = s.succeeded(j.ID)
	_, attempt, _ := s.stepState(j.ID)
	ev := s.eventTypes(j.ID)
	t.Logf("events: %v", ev)
	if attempt != 2 || !slices.Contains(ev, "step.lease_expired") || countOf(ev, "step.queued") < 2 {
		t.Fatalf("attempt %d events %v", attempt, ev)
	}
}

// Fault: SSE client disconnects after every event while the job's events are
// being committed.
// Invariant: resuming with Last-Event-ID never skips or repeats a committed
// event; the union equals the durable event log.
func TestAccSSEReconnectDuringCommits(t *testing.T) {
	s := newStack(t, stackOptions{})
	s.up()
	j := s.submit("sse")
	evs := s.client.followSSE(j.ID, 1, 2*time.Minute)
	want := s.eventTypes(j.ID)
	got := make([]string, len(evs))
	for i, e := range evs {
		got[i] = e.event
	}
	if !slices.Equal(got, want) {
		t.Fatalf("streamed %v, durable %v", got, want)
	}
}

// Fault: graceful SIGTERM of every role with work in flight, then a
// repeated setup (migrate again) and restart.
// Invariants: the worker stops claiming as soon as its drain starts (a free
// slot does not pick up work published during the drain), gives up its
// in-flight attempt within its budget without recording success, and every
// role exits 0; every accepted job survives and completes after the
// restart, with one effective result per input.
func TestAccGracefulShutdownUnderLoad(t *testing.T) {
	s := newStack(t, stackOptions{})
	// Two slots: while one attempt is held in its commit, the other slot
	// is free and fetching, so "no new claims during drain" is observable.
	s.extraEnv["worker-embedding"] = []string{"BOOELUO_WORKER_CONCURRENCY=2"}
	s.up()
	idle()
	g := s.commitGate()
	type in struct {
		id   string
		data []byte
	}
	first := in{s.submit("load-fixture").ID, s.fixtureBytes()}
	g.waitBlocked(30 * time.Second)
	if n := s.count("SELECT count(*) FROM job_steps WHERE attempt > 0"); n != 1 {
		t.Fatalf("%d steps claimed before the drain, want 1", n)
	}
	start := time.Now()
	s.signal("worker-embedding", syscall.SIGTERM)
	s.waitLog("worker-embedding", `"msg":"worker draining"`, 10*time.Second)

	// Work published while the worker drains with a free slot.
	accepted := []in{first}
	var during []string
	for i := 1; i <= 6; i++ {
		img := ppmImage(10 + i)
		r := s.client.upload(fmt.Sprintf("load-%d", i), "image/x-portable-pixmap", img)
		if r.code != 202 {
			t.Fatalf("upload %d = %d %s", i, r.code, r.body)
		}
		id := parseJob(t, r).ID
		accepted = append(accepted, in{id, img})
		during = append(during, id)
	}
	waitFor(t, "dispatches of the new jobs published during the drain", 20*time.Second, func() bool {
		return s.count("SELECT count(*) FROM outbox WHERE status = 'published' AND job_id = ANY($1::uuid[])", during) == len(during)
	})
	if s.procs["worker-embedding"].exited() {
		t.Fatal("worker exited before the new dispatches were published; the drain check is inconclusive")
	}
	code := s.waitExit("worker-embedding", 25*time.Second)
	t.Logf("worker-embedding: exit %d %s after SIGTERM with an attempt in flight and one slot free",
		code, time.Since(start).Round(time.Millisecond))
	if code != 0 {
		t.Fatalf("worker-embedding exited %d after SIGTERM", code)
	}
	if n := s.count("SELECT count(*) FROM job_steps WHERE job_id = ANY($1::uuid[]) AND attempt > 0", during); n != 0 {
		t.Fatalf("%d jobs published during the drain were claimed", n)
	}
	if n := s.count("SELECT count(*) FROM job_steps WHERE state IN ('running', 'succeeded')"); n != 1 {
		t.Fatalf("%d steps running or succeeded after the drain, want only the one in flight", n)
	}
	g.release()
	for _, r := range []string{"outbox", "coordinator", "api"} {
		code, took := s.term(r, 25*time.Second)
		t.Logf("%s: exit %d after %s", r, code, took.Round(time.Millisecond))
		if code != 0 {
			t.Fatalf("%s exited %d after SIGTERM", r, code)
		}
	}
	if n := s.count("SELECT count(*) FROM jobs"); n != len(accepted) {
		t.Fatalf("jobs = %d, accepted %d", n, len(accepted))
	}
	s.up() // migrate again (idempotent) and restart every role
	for _, a := range accepted {
		j := s.succeeded(a.id)
		assertVector(t, s.pool, j.Asset.ID, a.data)
	}
	if n := s.count("SELECT count(*) FROM embeddings"); n != len(accepted) {
		t.Fatalf("embeddings = %d, want %d", n, len(accepted))
	}
}

// Faults: staging quota exhausted, staged/fixture input with a wrong hash,
// input file unavailable.
// Invariants: no 202 and no job/asset/file for a rejected upload; no
// embedding for a mismatching input (permanent failure, no retry); an
// unavailable input is retried a bounded number of times, then fails.
func TestAccStagingAndInputFaults(t *testing.T) {
	s := newStack(t, stackOptions{uploadsMax: 1024, uploadsQuota: 2048})
	s.up()
	accepted, rejected := 0, 0
	for i := 0; i < 10 && rejected == 0; i++ {
		img := bigPPM(i) // ~780 bytes
		r := s.client.upload(fmt.Sprintf("quota-%d", i), "image/x-portable-pixmap", img)
		switch r.code {
		case 202:
			accepted++
		case 507:
			// One client fills the staging quota; with max_bytes_per_principal
			// equal to quota_bytes (the harness) its own share is reached at
			// the same point and checked first, so either code is the
			// expected refusal.
			if b := string(r.body); !strings.Contains(b, `"staging_quota_exceeded"`) &&
				!strings.Contains(b, `"staging_principal_quota_exceeded"`) {
				t.Fatalf("507 body %s", r.body)
			}
			rejected++
		default:
			t.Fatalf("upload %d = %d %s", i, r.code, r.body)
		}
	}
	if accepted == 0 || rejected == 0 {
		t.Fatalf("accepted %d rejected %d", accepted, rejected)
	}
	if n := s.count("SELECT count(*) FROM jobs"); n != accepted {
		t.Fatalf("jobs = %d, accepted %d", n, accepted)
	}
	if n := s.count("SELECT count(*) FROM assets WHERE source_type = 'staged_mock'"); n != accepted {
		t.Fatalf("staged assets = %d, accepted %d", n, accepted)
	}
	files := 0
	must(t, filepath.WalkDir(s.staging, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			if strings.HasSuffix(p, ".part") {
				t.Errorf("temporary file left: %s", p)
			}
			files++
		}
		return nil
	}))
	if files != accepted {
		t.Fatalf("staged files = %d, accepted %d", files, accepted)
	}

	// Wrong content under the registered fixture reference.
	path := filepath.Join(s.fixtures, "images", "gradient-4x4.ppm")
	must(t, os.WriteFile(path, ppmImage(99), 0o644))
	j := s.client.waitJob(s.submit("tampered").ID, time.Minute)
	if j.State != "failed" || j.Steps[0].Error == nil || j.Steps[0].Error.Code != "input_content_mismatch" ||
		j.Steps[0].Error.Category != "permanent" || j.Steps[0].Attempt != 1 {
		t.Fatalf("tampered input job = %+v", j)
	}
	// Input file missing: transient, retried within max_attempts, then failed.
	must(t, os.Remove(path))
	j = s.client.waitJob(s.submit("missing").ID, 2*time.Minute)
	if j.State != "failed" || j.Steps[0].Error == nil || j.Steps[0].Error.Code != "input_unavailable" || j.Steps[0].Attempt != 3 {
		t.Fatalf("missing input job = %+v", j)
	}
	var fixtureEmb int
	s.queryRow(`SELECT count(*) FROM embeddings e JOIN assets a ON a.id = e.asset_id WHERE a.source_type = 'fixture'`, nil, &fixtureEmb)
	if fixtureEmb != 0 {
		t.Fatalf("%d embeddings for a mismatching or missing input", fixtureEmb)
	}
}

// bigPPM returns a ~780-byte binary PPM (15x17 pixels).
func bigPPM(seed int) []byte {
	b := []byte("P6\n15 17\n255\n")
	for i := 0; i < 15*17; i++ {
		b = append(b, byte(seed*29+i), byte(seed*3+i*7), byte(i*13))
	}
	return b
}

// assertLive checks /health/live of roles with a readiness listener: a
// dependency outage must not make a role "not live".
func (s *stack) assertLive(roles ...string) {
	s.t.Helper()
	for _, r := range roles {
		resp, err := http.Get("http://" + s.health[r] + "/health/live")
		if err != nil {
			s.t.Fatalf("%s live: %v", r, err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			s.t.Fatalf("%s /health/live = %d during a dependency outage", r, resp.StatusCode)
		}
	}
}
