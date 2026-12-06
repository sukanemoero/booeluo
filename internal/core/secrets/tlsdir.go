package secrets

import (
	"errors"
	"fmt"
	"io/fs"
)

// Keys of a kubernetes.io/tls-style directory. tls.crt and tls.key are the
// keys of the Kubernetes TLS Secret type
// (https://kubernetes.io/docs/concepts/configuration/secret/#tls-secrets);
// ca.crt is the CA bundle key used by cert-manager and CloudNativePG CA
// secrets.
const (
	TLSKeyCA   = "ca.crt"
	TLSKeyCert = "tls.crt"
	TLSKeyKey  = "tls.key"
)

// TLSBundle is the PEM material of a TLS directory. Each part is optional;
// Cert and Key are present together or not at all.
type TLSBundle struct {
	CA   []byte
	Cert []byte
	Key  Secret
}

// ReadTLSDir reads ca.crt, tls.crt and tls.key from dir as one bundle (see
// ReadDirKey for the confinement rules). Missing keys are left empty; a
// certificate without its key (or the reverse) is an error, because a
// bundle's caller uses both. Callers that combine the directory with other
// sources per item (as package config does) read the keys they use with
// ReadDirKey instead and check the pair on the final result.
func ReadTLSDir(dir string) (TLSBundle, error) {
	var b TLSBundle
	read := func(key string) (string, error) {
		raw, err := ReadDirKey(dir, key, MaxPEMBytes)
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		v, err := Normalize(raw, ModePEM)
		if err != nil {
			return "", fmt.Errorf("tls directory %s: key %s: %w", dir, key, err)
		}
		return v, nil
	}
	ca, err := read(TLSKeyCA)
	if err != nil {
		return TLSBundle{}, err
	}
	cert, err := read(TLSKeyCert)
	if err != nil {
		return TLSBundle{}, err
	}
	key, err := read(TLSKeyKey)
	if err != nil {
		return TLSBundle{}, err
	}
	if (cert == "") != (key == "") {
		return TLSBundle{}, fmt.Errorf("tls directory %s: %s and %s must be present together", dir, TLSKeyCert, TLSKeyKey)
	}
	if ca != "" {
		b.CA = []byte(ca)
	}
	if cert != "" {
		b.Cert = []byte(cert)
	}
	b.Key = New(key)
	return b, nil
}
