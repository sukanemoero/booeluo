package config

import (
	"strings"
	"testing"
	"time"
)

// Tests of the security and attributes sections (S2 security-image).

// secBase is ingestionBase with the ingestion staging root worker-ingestion
// requires.
var secBase = ingestionBase + "ingestion:\n" + stagingOnly

func TestSecurityDefaultsAndScope(t *testing.T) {
	cfg, err := loadIngestion(RoleWorkerIngestion, secBase, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	s := cfg.Security
	if s.MaxBytes != 16<<20 || s.MaxPixels != 16<<20 || s.ClamAV.Address != "127.0.0.1:3310" || s.ClamAV.StreamMaxBytes < s.MaxBytes ||
		s.MaxSignatureAge != 72*time.Hour || s.Decoder.Isolation != "best_effort" || s.PreviewMaxSide != 512 {
		t.Fatalf("security defaults = %+v", s)
	}
	if cfg.Attributes != (AttributesConfig{}) {
		t.Fatal("attributes section exposed to worker-ingestion")
	}
	for _, r := range []Role{RoleWorkerMetadata, RoleAPI} {
		cfg, err := loadIngestion(r, ingestionBase, nil)
		if err != nil {
			t.Fatalf("%s: %v", r, err)
		}
		if cfg.Security != (SecurityConfig{}) {
			t.Fatalf("%s sees the security section", r)
		}
	}
}

func TestSecurityValidation(t *testing.T) {
	cases := map[string]string{
		"stream_max_bytes":  "security:\n  clamav:\n    stream_max_bytes: 1048576\n",
		"address":           "security:\n  clamav:\n    address: \"\"\n",
		"network":           "security:\n  clamav:\n    network: udp\n",
		"max_frames":        "security:\n  max_frames: 2\n",
		"memory_bytes":      "security:\n  decoder:\n    memory_bytes: 268435456\n",
		"isolation":         "security:\n  decoder:\n    isolation: maybe\n",
		"max_signature_age": "security:\n  max_signature_age: 10m\n",
	}
	for want, y := range cases {
		_, err := loadIngestion(RoleWorkerIngestion, secBase+y, nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", want, err)
		}
	}
	cfg, err := loadIngestion(RoleWorkerIngestion, secBase+"security:\n  clamav:\n    address: 10.0.0.5:3310\n    scan_timeout: 2m\n  verdict_reuse: 0s\n", fakeEnv{"BOOELUO_SECURITY_CLAMAV_ADDRESS": "127.0.0.1:55730"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Security.ClamAV.Address != "127.0.0.1:55730" || cfg.Security.ClamAV.ScanTimeout != 2*time.Minute || cfg.Security.VerdictReuse != 0 {
		t.Fatalf("security = %+v", cfg.Security)
	}
}

func TestSecurityCrossRoleUploadBound(t *testing.T) {
	y := strings.Replace(secBase, "api:\n", "api:\n  uploads:\n    enabled: true\n    staging_root: /tmp/x\n    max_bytes: 2097152\n", 1) +
		"security:\n  max_bytes: 1048576\n  clamav:\n    stream_max_bytes: 1048576\n"
	_, err := loadIngestion(RoleWorkerIngestion, y, nil)
	if err == nil || !strings.Contains(err.Error(), "exceeds security.max_bytes") {
		t.Fatalf("cross role: %v", err)
	}
}

func TestAttributesRole(t *testing.T) {
	cfg, err := loadIngestion(RoleWorkerAttributes, ingestionBase+"attributes:\n  artifact_root: /var/lib/booeluo/artifacts\n  worker:\n    concurrency: 2\n", nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Attributes.ArtifactRoot != "/var/lib/booeluo/artifacts" || cfg.Attributes.Worker.Concurrency != 2 || !cfg.Booru.Enabled {
		t.Fatalf("attributes = %+v", cfg.Attributes)
	}
	if cfg.Security.Decoder.Timeout == 0 || cfg.Ingestion != (IngestionConfig{}) {
		t.Fatal("decoder bounds missing or foreign section exposed")
	}
	if !RoleWorkerAttributes.Valid() || !RoleWorkerAttributes.Requires(DependencyBooru) || !RoleWorkerAttributes.usesHealthListener() {
		t.Fatal("role wiring")
	}
	if _, err := loadIngestion(RoleWorkerAttributes, ingestionBase+"attributes:\n  worker:\n    handler_timeout: 10s\n", nil); err == nil {
		t.Fatal("handler_timeout below the read + decode budget accepted")
	}
}
