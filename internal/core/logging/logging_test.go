package logging

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

func TestJSONIncludesRoleAndLevelFilter(t *testing.T) {
	var buf bytes.Buffer
	log, err := New(&buf, Options{Level: slog.LevelInfo, Format: "json", Role: "worker-embedding", Version: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	log.Debug("hidden")
	log.Info("hello", "job_id", "j1")

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("got %d lines, want 1 (debug filtered): %q", len(lines), buf.String())
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	for k, want := range map[string]string{"msg": "hello", "role": "worker-embedding", "version": "dev", "job_id": "j1", "level": "INFO"} {
		if rec[k] != want {
			t.Errorf("%s = %v, want %q", k, rec[k], want)
		}
	}
}

func TestTextFormat(t *testing.T) {
	var buf bytes.Buffer
	log, err := New(&buf, Options{Format: "text", Role: "api"})
	if err != nil {
		t.Fatal(err)
	}
	log.Info("hi")
	if !strings.Contains(buf.String(), "role=api") || !strings.Contains(buf.String(), "msg=hi") {
		t.Fatalf("unexpected text output %q", buf.String())
	}
}

func TestInvalidOptions(t *testing.T) {
	var buf bytes.Buffer
	if _, err := New(&buf, Options{Format: "xml", Role: "api"}); err == nil {
		t.Error("unknown format accepted")
	}
	if _, err := New(&buf, Options{}); err == nil {
		t.Error("missing role accepted")
	}
	if _, err := New(nil, Options{Role: "api"}); err == nil {
		t.Error("nil writer accepted")
	}
}
