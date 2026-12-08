package health

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	corehealth "github.com/sukanemoero/booeluo/internal/core/health"
)

func TestValidateLoopbackAddress(t *testing.T) {
	for _, ok := range []string{"127.0.0.1:9101", "127.1.2.3:1", "[::1]:65535", "localhost:8080"} {
		if err := ValidateLoopbackAddress(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "127.0.0.1", ":9101", "0.0.0.0:9101", "[::]:9101", "10.0.0.1:9101",
		"example.com:80", "127.0.0.1:0", "127.0.0.1:70000", "127.0.0.1:http"} {
		if err := ValidateLoopbackAddress(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestReadyURL(t *testing.T) {
	for in, want := range map[string]string{
		"0.0.0.0:8080":   "http://127.0.0.1:8080/health/ready",
		":8080":          "http://127.0.0.1:8080/health/ready",
		"[::]:8080":      "http://[::1]:8080/health/ready",
		"127.0.0.1:9101": "http://127.0.0.1:9101/health/ready",
	} {
		got, err := ReadyURL(in, false)
		if err != nil || got != want {
			t.Errorf("ReadyURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if got, _ := ReadyURL("127.0.0.1:8443", true); got != "https://127.0.0.1:8443/health/ready" {
		t.Errorf("https URL = %q", got)
	}
	if _, err := ReadyURL("nonsense", false); err == nil {
		t.Error("invalid address accepted")
	}
}

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestListenRejectsInvalidOptions(t *testing.T) {
	if _, err := ListenRole("0.0.0.0:1", nil, nil, nil); err == nil {
		t.Error("non-loopback address accepted")
	}
	if _, err := Listen(Options{Address: freePort(t)}); err == nil {
		t.Error("missing aggregators accepted")
	}
	dup := corehealth.CheckFunc("x", func(context.Context) corehealth.Result { return corehealth.OK() })
	if _, err := ListenRole(freePort(t), nil, []corehealth.Checker{dup}, []corehealth.Registration{{Checker: dup}}); err == nil {
		t.Error("duplicate check accepted")
	}
}

// switchable is a checker whose result the test flips.
type switchable struct {
	name string
	code string
	down atomic.Bool
}

func (s *switchable) Name() string { return s.name }
func (s *switchable) Check(context.Context) corehealth.Result {
	if s.down.Load() {
		return corehealth.Failing(s.code, errors.New("secret detail db.internal:5432"))
	}
	return corehealth.OK()
}

func get(t *testing.T, addr, path string) (int, Body) {
	t.Helper()
	resp, err := http.Get("http://" + addr + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var raw bytes.Buffer
	_, _ = raw.ReadFrom(resp.Body)
	if strings.Contains(raw.String(), "secret") || strings.Contains(raw.String(), "db.internal") {
		t.Fatalf("detail leaked: %s", raw.String())
	}
	var b Body
	_ = json.Unmarshal(raw.Bytes(), &b)
	return resp.StatusCode, b
}

// Live depends only on the live checkers; ready on live + required ready
// checkers; an optional failing check is named but does not fail
// readiness. The -healthcheck command follows /health/ready.
func TestRoleTransitions(t *testing.T) {
	loop := &switchable{name: "loop", code: corehealth.CodeLoopStalled}
	db := &switchable{name: "postgres", code: corehealth.CodeDatabaseUnavailable}
	opt := &switchable{name: "staging", code: "staging_not_writable"}
	s, err := ListenRole(freePort(t), nil, []corehealth.Checker{loop},
		[]corehealth.Registration{{Checker: db, Required: true}, {Checker: opt}})
	if err != nil {
		t.Fatal(err)
	}
	// A second listener on the same address fails at Listen.
	if _, err := ListenRole(s.Addr(), nil, nil, nil); err == nil {
		t.Fatal("port conflict not reported")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()

	expect := func(path string, code int, status string, failing ...string) {
		t.Helper()
		// Readiness is cached for a second.
		deadline := time.Now().Add(3 * time.Second)
		for {
			c, b := get(t, s.Addr(), path)
			if c == code && b.Status == status && strings.Join(b.Failing, ",") == strings.Join(failing, ",") {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s = %d %+v, want %d %s %v", path, c, b, code, status, failing)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	var out bytes.Buffer
	expect("/health/live", 200, "live")
	expect("/health/ready", 200, "ready")
	if rc := CheckCommand(&out, s.Addr(), false, 2*time.Second); rc != 0 {
		t.Fatalf("CheckCommand ready = %d %q", rc, out.String())
	}
	opt.down.Store(true)
	expect("/health/ready", 200, "ready", "staging")
	db.down.Store(true)
	expect("/health/live", 200, "live")
	expect("/health/ready", 503, "not_ready", "postgres", "staging")
	if rc := CheckCommand(&out, s.Addr(), false, 2*time.Second); rc != 1 || !strings.Contains(out.String(), "503") {
		t.Fatalf("CheckCommand not ready = %d %q", rc, out.String())
	}
	loop.down.Store(true)
	expect("/health/live", 503, "not_live", "loop")
	expect("/health/ready", 503, "not_ready", "loop", "postgres", "staging")
	loop.down.Store(false)
	db.down.Store(false)
	opt.down.Store(false)
	expect("/health/ready", 200, "ready")
	if c, _ := get(t, s.Addr(), "/nope"); c != 404 {
		t.Fatalf("unknown path = %d", c)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
	if rc := CheckCommand(&out, s.Addr(), false, time.Second); rc != 1 {
		t.Fatal("CheckCommand succeeded after shutdown")
	}
	_ = s.Close()
}

func TestReadyBody(t *testing.T) {
	code, b := ReadyBody(corehealth.Report{Status: corehealth.StatusOK})
	if code != 200 || b.Status != "ready" || b.Failing != nil {
		t.Fatalf("%d %+v", code, b)
	}
	code, b = ReadyBody(corehealth.Report{Status: corehealth.StatusFailing, Checks: []corehealth.CheckReport{
		{Name: "schema", Required: true, Result: corehealth.Failing(corehealth.CodeSchemaNotReady, nil)}}})
	if code != 503 || b.Status != "not_ready" || len(b.Failing) != 1 || b.Failing[0] != "schema" {
		t.Fatalf("%d %+v", code, b)
	}
}

func TestCheckCommandWithoutAddress(t *testing.T) {
	var out bytes.Buffer
	if rc := CheckCommand(&out, "", false, time.Second); rc != 1 || !strings.Contains(out.String(), "listen_address") {
		t.Fatalf("rc=%d out=%q", rc, out.String())
	}
}
