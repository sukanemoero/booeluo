package secrets

import (
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
)

// Keys of a CloudNativePG application secret (<cluster>-app, type
// kubernetes.io/basic-auth) used by ReadCNPGAppSecret. The operator writes
// username, user, password, dbname, host, port, pgpass, uri, jdbc-uri,
// fqdn-uri and fqdn-jdbc-uri (cloudnative-pg pkg/specs/secrets.go;
// https://cloudnative-pg.io/docs/current/applications). Other keys are
// ignored.
const (
	CNPGKeyUsername = "username"
	CNPGKeyUser     = "user"
	CNPGKeyPassword = "password"
	CNPGKeyHost     = "host"
	CNPGKeyPort     = "port"
	CNPGKeyDBName   = "dbname"
	CNPGKeyURI      = "uri"
)

// CNPGAppSecret is a CloudNativePG-style application secret directory.
// Username and Password are required; the other fields are optional (zero
// when the key is absent), so a hand-made directory with only username and
// password is accepted.
type CNPGAppSecret struct {
	Username string
	Password Secret
	Host     string
	Port     int
	DBName   string
	// URI is the libpq connection URI (it embeds the password).
	URI Secret
}

// ValidHost reports whether h is a single PostgreSQL host name or address:
// non-empty, at most 253 bytes, without whitespace, control characters, URL
// delimiters (/ ? # @) or list separators (, ;), so it can never expand into
// a multi-host connection (pgx/libpq accept comma-separated host lists).
// IPv6 addresses (with ':') are allowed.
func ValidHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	for _, r := range h {
		if r <= ' ' || r == 0x7f || strings.ContainsRune("/?#@,;", r) {
			return false
		}
	}
	return true
}

// ReadCNPGAppSecret reads and validates a CloudNativePG-style application
// secret mounted as a directory (one file per key). Errors name keys only.
func ReadCNPGAppSecret(dir string) (CNPGAppSecret, error) {
	var out CNPGAppSecret
	get := func(key string, mode Mode) (string, bool, error) {
		raw, err := ReadDirKey(dir, key, mode.maxBytes())
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		v, err := Normalize(raw, mode)
		if err != nil {
			return "", false, fmt.Errorf("cnpg secret %s: key %s: %w", dir, key, err)
		}
		return v, true, nil
	}
	var errs []error
	user, ok, err := get(CNPGKeyUsername, ModeLine)
	if err == nil && !ok {
		user, ok, err = get(CNPGKeyUser, ModeLine)
	}
	switch {
	case err != nil:
		errs = append(errs, err)
	case !ok:
		errs = append(errs, fmt.Errorf("cnpg secret %s: key %s is required", dir, CNPGKeyUsername))
	case strings.ContainsAny(user, " \t"):
		errs = append(errs, fmt.Errorf("cnpg secret %s: key %s must not contain whitespace", dir, CNPGKeyUsername))
	default:
		out.Username = user
	}
	pw, ok, err := get(CNPGKeyPassword, ModeLine)
	switch {
	case err != nil:
		errs = append(errs, err)
	case !ok:
		errs = append(errs, fmt.Errorf("cnpg secret %s: key %s is required", dir, CNPGKeyPassword))
	default:
		out.Password = New(pw)
	}
	host, ok, err := get(CNPGKeyHost, ModeLine)
	switch {
	case err != nil:
		errs = append(errs, err)
	case ok && !ValidHost(host):
		errs = append(errs, fmt.Errorf("cnpg secret %s: key %s must be a host name or address", dir, CNPGKeyHost))
	default:
		out.Host = host
	}
	port, ok, err := get(CNPGKeyPort, ModeLine)
	if err != nil {
		errs = append(errs, err)
	} else if ok {
		n, perr := strconv.Atoi(port)
		if perr != nil || n < 1 || n > 65535 {
			errs = append(errs, fmt.Errorf("cnpg secret %s: key %s must be a port between 1 and 65535", dir, CNPGKeyPort))
		} else {
			out.Port = n
		}
	}
	db, ok, err := get(CNPGKeyDBName, ModeLine)
	switch {
	case err != nil:
		errs = append(errs, err)
	case ok && strings.ContainsAny(db, " \t/"):
		errs = append(errs, fmt.Errorf("cnpg secret %s: key %s must be a database name", dir, CNPGKeyDBName))
	default:
		out.DBName = db
	}
	uri, ok, err := get(CNPGKeyURI, ModeLine)
	if err != nil {
		errs = append(errs, err)
	} else if ok {
		out.URI = New(uri)
	}
	if err := errors.Join(errs...); err != nil {
		return CNPGAppSecret{}, err
	}
	return out, nil
}
