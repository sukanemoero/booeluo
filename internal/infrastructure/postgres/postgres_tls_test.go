package postgres

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sukanemoero/booeluo/internal/core/config"
)

// writeTestCert writes a self-signed certificate and its private key as PEM
// files and returns their paths.
func writeTestCert(t *testing.T, dir, name string) (certPath, keyPath string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: name},
		DNSNames:              []string{"db.example.test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPath = filepath.Join(dir, name+".pem")
	keyPath = filepath.Join(dir, name+".key")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func TestPoolConfigTLS(t *testing.T) {
	base := config.PostgresConfig{Host: "db.example.test", Port: 5432, Database: "d", User: "u", Schema: "public",
		MaxConns: 2, Password: config.NewSecret("pw")}

	// Default: TLS off.
	off := base
	off.SSLMode = "disable"
	pc, err := PoolConfig(off, "")
	if err != nil {
		t.Fatal(err)
	}
	if pc.ConnConfig.TLSConfig != nil {
		t.Fatal("sslmode disable must not configure TLS")
	}

	dir := t.TempDir()
	caPath, _ := writeTestCert(t, dir, "ca")
	certPath, keyPath := writeTestCert(t, dir, "client")

	on := base
	on.SSLMode, on.SSLRootCert, on.SSLCert, on.SSLKey = "verify-full", caPath, certPath, keyPath
	pc, err = PoolConfig(on, "")
	if err != nil {
		t.Fatalf("PoolConfig with TLS files: %v", err)
	}
	tc := pc.ConnConfig.TLSConfig
	if tc == nil || tc.InsecureSkipVerify && tc.VerifyPeerCertificate == nil {
		t.Fatalf("verify-full must verify the server: %+v", tc)
	}
	// pgx loads and validates the client certificate and key while parsing
	// and attaches them at connect time (not visible on TLSConfig); the
	// missing/garbage key cases below prove the files are used.
	if tc.ServerName != "db.example.test" || tc.RootCAs == nil {
		t.Fatalf("TLS config = server %q roots %v", tc.ServerName, tc.RootCAs != nil)
	}
	if strings.Contains(pc.ConnString(), "pw") && strings.Contains(pc.ConnString(), "password") {
		t.Error("connection string contains the password")
	}

	missing := on
	missing.SSLRootCert = filepath.Join(dir, "does-not-exist.pem")
	if _, err := PoolConfig(missing, ""); err == nil {
		t.Fatal("missing CA file accepted")
	}
	missingKey := on
	missingKey.SSLKey = filepath.Join(dir, "does-not-exist.key")
	if _, err := PoolConfig(missingKey, ""); err == nil {
		t.Fatal("missing client key accepted")
	}
	garbage := filepath.Join(dir, "garbage.key")
	if err := os.WriteFile(garbage, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	badKey := on
	badKey.SSLKey = garbage
	if _, err := PoolConfig(badKey, ""); err == nil {
		t.Fatal("invalid client key accepted")
	}
}
