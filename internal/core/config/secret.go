package config

import "log/slog"

const redacted = "[REDACTED]"

// Secret holds a sensitive value. Its formatting, logging and marshaling
// methods never reveal the value; call Reveal only where the value is handed
// to a client library.
type Secret struct {
	value string
}

// NewSecret wraps a sensitive value.
func NewSecret(v string) Secret { return Secret{value: v} }

// Reveal returns the underlying value.
func (s Secret) Reveal() string { return s.value }

// Empty reports whether no value is set.
func (s Secret) Empty() bool { return s.value == "" }

// String implements fmt.Stringer without exposing the value.
func (s Secret) String() string { return redacted }

// GoString implements fmt.GoStringer without exposing the value.
func (s Secret) GoString() string { return redacted }

// LogValue implements slog.LogValuer without exposing the value.
func (s Secret) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalText implements encoding.TextMarshaler without exposing the value.
func (s Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }
