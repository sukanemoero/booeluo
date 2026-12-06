package secrets

import "log/slog"

const redacted = "[REDACTED]"

// Secret holds a sensitive value. Its formatting, logging and marshaling
// methods never reveal the value; call Reveal only where the value is handed
// to a client library.
type Secret struct {
	value string
}

// New wraps a sensitive value.
func New(v string) Secret { return Secret{value: v} }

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

// UnmarshalText implements encoding.TextUnmarshaler so a direct value can be
// decoded from a configuration file (YAML scalar). The text is stored as is;
// Resolver validates it.
func (s *Secret) UnmarshalText(b []byte) error {
	s.value = string(b)
	return nil
}
