package config

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"sync"
	"time"
)

// testPEM is a generated, test-only self-signed certificate (usable as CA,
// server and client certificate) and its private key.
type testPEMPair struct{ cert, key string }

var (
	testPEMOnce sync.Once
	testPEMVal  testPEMPair
	testPEM2Val testPEMPair
)

func genTestPEM(cn string) testPEMPair {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn}, DNSNames: []string{cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		panic(err)
	}
	kder, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		panic(err)
	}
	return testPEMPair{
		cert: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		key:  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kder})),
	}
}

// testPEMs returns two independent generated pairs.
func testPEMs() (testPEMPair, testPEMPair) {
	testPEMOnce.Do(func() {
		testPEMVal = genTestPEM("test-a.example")
		testPEM2Val = genTestPEM("test-b.example")
	})
	return testPEMVal, testPEM2Val
}

// addTestTLSFiles adds PEM files at the paths used by the tests.
func addTestTLSFiles(f fakeFS) {
	a, _ := testPEMs()
	for _, dir := range []string{"/run/tls/", "/env/"} {
		for _, name := range []string{"ca.pem", "pg-ca.pem", "nats-ca.pem", "c.pem", "client.pem", "api.pem"} {
			f[dir+name] = a.cert
		}
		for _, name := range []string{"c.key", "client.key", "api.key"} {
			f[dir+name] = a.key
		}
	}
}
