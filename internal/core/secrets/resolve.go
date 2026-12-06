// Package secrets resolves sensitive settings (passwords, tokens, TLS keys
// and certificates) from a direct value, an environment variable, a file or
// a key of a secret directory, with one precedence rule for every setting:
//
//	file > secret directory key > direct value
//
// and, within each kind, the environment variable over the value from the
// configuration file. When more than one kind is configured the
// higher-precedence one is used and a warning naming the setting (never the
// value) is recorded.
//
// A secret directory holds one file per key, the layout of a Compose
// secret/bind mount and of a mounted Kubernetes Secret volume (including its
// "..data" symlink indirection); see ReadDirKey. Format adapters read
// CloudNativePG-style application secrets (ReadCNPGAppSecret) and
// kubernetes.io/tls-style directories (ReadTLSDir).
//
// The package has no infrastructure dependencies. Values are carried as
// Secret, whose formatting, logging and marshaling never reveal them, and no
// error or warning includes a value or file content.
package secrets

import (
	"bytes"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"
)

// Size limits of a resolved value.
const (
	// MaxLineBytes bounds single-line secrets (passwords, tokens).
	MaxLineBytes = 4 << 10
	// MaxPEMBytes bounds PEM material (CA bundles, certificate chains, keys).
	MaxPEMBytes = 1 << 20
)

// Mode selects how a value is validated and normalized.
type Mode int

const (
	// ModeLine is a single line: one trailing "\n" (or "\r\n") is removed;
	// the rest must be non-empty and contain no CR, LF or NUL.
	ModeLine Mode = iota + 1
	// ModePEM is PEM text (possibly several blocks): surrounding whitespace
	// is trimmed; it must contain at least one PEM block and no NUL.
	ModePEM
)

func (m Mode) maxBytes() int {
	if m == ModePEM {
		return MaxPEMBytes
	}
	return MaxLineBytes
}

// Source describes where one setting may come from. Name is the setting
// name used in errors and warnings (e.g. "postgres.password").
type Source struct {
	Name string
	// Value is the direct value from the configuration file.
	Value Secret
	// Env names an environment variable holding the direct value; when it
	// is set it replaces Value. Set but empty is an error.
	Env string
	// File is a path to a file holding the value.
	File string
	// FileEnv names an environment variable holding a file path; when it
	// is set it replaces File. Set but empty is an error.
	FileEnv string
	// Dir and Key select a key of a secret directory (see ReadDirKey).
	Dir string
	Key string
	// Optional makes a key that is missing from Dir count as not
	// configured (instead of an error).
	Optional bool
}

// Resolver resolves Sources and collects warnings. The zero value uses the
// process environment and file system.
type Resolver struct {
	// ReadFile reads a file named by Source.File. Default: regular files
	// only, reading at most MaxPEMBytes+1 bytes.
	ReadFile func(path string) ([]byte, error)
	// LookupEnv defaults to os.LookupEnv.
	LookupEnv func(name string) (string, bool)

	warnings []string
}

// Warnings returns the warnings recorded so far. They name settings and
// sources, never values.
func (r *Resolver) Warnings() []string { return append([]string(nil), r.warnings...) }

func (r *Resolver) lookup(name string) (string, bool) {
	if r.LookupEnv != nil {
		return r.LookupEnv(name)
	}
	return os.LookupEnv(name)
}

func (r *Resolver) readFile(path string) ([]byte, error) {
	if r.ReadFile != nil {
		return r.ReadFile(path)
	}
	return ReadFileLimited(path, MaxPEMBytes)
}

// Resolve returns the value of src (empty when nothing is configured).
func (r *Resolver) Resolve(src Source, mode Mode) (Secret, error) {
	if mode != ModeLine && mode != ModePEM {
		return Secret{}, fmt.Errorf("%s: unknown secret mode", src.Name)
	}
	value, file := src.Value, src.File
	if src.Env != "" {
		if v, ok := r.lookup(src.Env); ok {
			if v == "" {
				return Secret{}, fmt.Errorf("%s is set but empty", src.Env)
			}
			value = New(v)
		}
	}
	if src.FileEnv != "" {
		if v, ok := r.lookup(src.FileEnv); ok {
			if v == "" {
				return Secret{}, fmt.Errorf("%s is set but empty", src.FileEnv)
			}
			file = v
		}
	}

	// The secret directory is read up front (only when configured) so a
	// warning is recorded only for a key that actually exists.
	var dirRaw []byte
	hasDir := false
	if src.Dir != "" {
		raw, err := ReadDirKey(src.Dir, src.Key, mode.maxBytes())
		switch {
		case err == nil:
			dirRaw, hasDir = raw, true
		case src.Optional && errors.Is(err, fs.ErrNotExist):
		case file != "":
			// The file wins; a broken directory entry it overrides is
			// not fatal.
		default:
			return Secret{}, fmt.Errorf("%s: %w", src.Name, err)
		}
	}

	var used string
	var raw []byte
	var others []string
	switch {
	case file != "":
		used = "file"
		if hasDir {
			others = append(others, "secret directory key "+src.Key)
		}
		if !value.Empty() {
			others = append(others, "direct value")
		}
		b, err := r.readFile(file)
		if err != nil {
			// The OS error names the path, never content.
			return Secret{}, fmt.Errorf("%s: read file: %w", src.Name, err)
		}
		raw = b
	case hasDir:
		used = "secret directory key " + src.Key
		if !value.Empty() {
			others = append(others, "direct value")
		}
		raw = dirRaw
	case !value.Empty():
		raw = []byte(value.Reveal())
	default:
		return Secret{}, nil
	}
	if len(others) > 0 {
		r.warnings = append(r.warnings, fmt.Sprintf("%s: %s and %s are both configured; using the %s",
			src.Name, used, strings.Join(others, " and "), used))
	}
	v, err := Normalize(raw, mode)
	if err != nil {
		return Secret{}, fmt.Errorf("%s: %w", src.Name, err)
	}
	return New(v), nil
}

// Normalize validates raw for mode and returns the normalized value. Errors
// never include the value.
func Normalize(raw []byte, mode Mode) (string, error) {
	if len(raw) > mode.maxBytes() {
		return "", fmt.Errorf("value exceeds %d bytes", mode.maxBytes())
	}
	switch mode {
	case ModeLine:
		v := strings.TrimSuffix(string(raw), "\n")
		v = strings.TrimSuffix(v, "\r")
		if v == "" {
			return "", errors.New("value is empty")
		}
		if strings.ContainsAny(v, "\r\n\x00") {
			return "", errors.New("value must be a single line")
		}
		return v, nil
	case ModePEM:
		v := bytes.TrimSpace(raw)
		if len(v) == 0 {
			return "", errors.New("value is empty")
		}
		if bytes.IndexByte(v, 0) >= 0 {
			return "", errors.New("value must be PEM text")
		}
		if block, _ := pem.Decode(v); block == nil {
			return "", errors.New("value contains no PEM block")
		}
		return string(v) + "\n", nil
	}
	return "", errors.New("unknown secret mode")
}

// ReadFileLimited reads a regular file, failing when it exceeds limit
// bytes. The file is opened with O_NONBLOCK and checked on the opened
// descriptor (fstat), so a FIFO or device at the path is rejected without
// blocking and without a check/use race.
func ReadFileLimited(path string, limit int) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err := requireRegular(f, path); err != nil {
		return nil, err
	}
	return readLimited(f, path, limit)
}

// requireRegular fails unless the opened file is a regular file.
func requireRegular(f *os.File, name string) error {
	st, err := f.Stat()
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", name)
	}
	return nil
}

func readLimited(r io.Reader, name string, limit int) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", name, limit)
	}
	return b, nil
}
