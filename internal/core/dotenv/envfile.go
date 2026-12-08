// Package dotenv parses booeluo's optional root `.env` file: a deliberately
// small, non-executable, bounded dotenv grammar (CONFIGURATION.md "Dotenv
// grammar and safety"). It performs no shell execution, interpolation,
// filesystem access, process-environment mutation or logging of values; a
// parsed file is plain string data, never sourced or evaluated.
//
// Ported from the reviewed .booeluo-task/seed/go-envfile seed (same grammar
// and tests), adapted to this module instead of its own go.mod.
package dotenv

import (
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxBytes bounds a parsed dotenv file.
const MaxBytes = 1 << 20

// Parse reads a bounded UTF-8 file. It performs no shell execution,
// interpolation, filesystem access, process-environment mutation, or
// logging of values. The grammar: UTF-8 with an optional BOM, LF or CRLF
// line endings, blank lines and full-line `#` comments, KEY=VALUE
// assignments with an optional `export ` prefix, single- or double-quoted
// values (double quotes support Go-style backslash escapes), and unquoted
// values where an unescaped `#` preceded by whitespace (or at the start)
// begins a trailing comment. `$name`, `${name}` and “ `cmd` “ are literal
// text: never expanded or executed. Duplicate keys, malformed assignments,
// invalid encodings, NUL bytes and multiline values are rejected. An empty
// value (`KEY=`) is parsed as present-and-empty, distinct from an absent
// key.
func Parse(r io.Reader) (map[string]string, error) {
	if r == nil {
		return nil, fmt.Errorf("dotenv: nil reader")
	}
	b, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("dotenv: read failed")
	}
	if len(b) > MaxBytes {
		return nil, fmt.Errorf("dotenv: file exceeds size limit")
	}
	if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return nil, fmt.Errorf("dotenv: invalid text encoding")
	}
	b = bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
	out := make(map[string]string)
	for i, raw := range strings.Split(string(b), "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") || strings.HasPrefix(line, "export\t") {
			line = strings.TrimSpace(line[len("export"):])
		}
		k, v, ok := strings.Cut(line, "=")
		k = strings.TrimSpace(k)
		if !ok || !validKey(k) {
			return nil, lineError(i+1, "invalid assignment")
		}
		if _, ok := out[k]; ok {
			return nil, lineError(i+1, "duplicate key")
		}
		value, ok := parseValue(strings.TrimSpace(v))
		if !ok || strings.ContainsAny(value, "\x00\r\n") {
			return nil, lineError(i+1, "invalid or multiline value")
		}
		out[k] = value
	}
	return out, nil
}

func lineError(n int, reason string) error {
	// Do not include a key/value/snippet: malformed keys can themselves be secrets.
	return fmt.Errorf("dotenv: line %d: %s", n, reason)
}

func validKey(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func parseValue(s string) (string, bool) {
	if s == "" {
		return "", true
	}
	if s[0] != '\'' && s[0] != '"' {
		// A # starts a comment only at the beginning or after space/tab.
		for i := range s {
			if s[i] == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t') {
				return strings.TrimRight(s[:i], " \t"), true
			}
		}
		return strings.TrimRight(s, " \t"), true
	}
	quote := s[0]
	for i := 1; i < len(s); i++ {
		if quote == '"' && s[i] == '\\' {
			i++
			continue
		}
		if s[i] != quote {
			continue
		}
		tail := strings.TrimSpace(s[i+1:])
		if tail != "" && !strings.HasPrefix(tail, "#") {
			return "", false
		}
		if quote == '\'' {
			return s[1:i], true
		}
		value, err := strconv.Unquote(s[:i+1])
		return value, err == nil
	}
	return "", false
}

// Overlay returns a lookup without changing os.Environ. A present-but-empty
// process value wins, so callers can reject an empty required secret rather
// than silently fall back to a different credential. env is copied; it is
// safe to mutate the caller's map after calling Overlay.
func Overlay(process func(string) (string, bool), env map[string]string) func(string) (string, bool) {
	copyMap := make(map[string]string, len(env))
	for k, v := range env {
		copyMap[k] = v
	}
	return func(k string) (string, bool) {
		if process != nil {
			if v, ok := process(k); ok {
				return v, true
			}
		}
		v, ok := copyMap[k]
		return v, ok
	}
}
