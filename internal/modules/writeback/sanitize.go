package writeback

import (
	"fmt"
	"regexp"
	"strings"
)

// MaxTagLength bounds a tag name.
const MaxTagLength = 100

// plainTag is the only accepted tag shape: lower-case ASCII letters,
// digits and a few punctuation characters, starting with a letter, digit
// or one of _ ( ) ! ? ' . (never '-', '~' or '+').
var plainTag = regexp.MustCompile(`^[a-z0-9_()!?'.][a-z0-9_()!?'.-]*$`)

// metatags are exact names Moebooru interprets as commands, not tags
// (post/tag_methods.rb commit_metatags/commit_tags: hold, unhold, show,
// hide, +flag, q/s/e rating shortcuts) plus names that must never be set
// by AI output.
var metatags = map[string]bool{
	"hold": true, "unhold": true, "show": true, "hide": true, "flag": true,
	"q": true, "s": true, "e": true, "tagme": true,
}

// SanitizeTag returns the canonical form of a plain tag name or an
// ErrUnsafeTag error. Leading/trailing whitespace is trimmed and spaces
// inside are not accepted (callers convert words with '_' themselves).
// Upper-case letters are lowered (Moebooru lowers tags); everything else
// outside the plain shape is refused: ':' (metatags such as rating:,
// source:, pool:, parent:, child: and type prefixes such as character:),
// a leading '-', '~' or '+', '%', ',', '*', whitespace, non-ASCII.
func SanitizeTag(raw string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case t == "":
		return "", fmt.Errorf("%w: empty", ErrUnsafeTag)
	case len(t) > MaxTagLength:
		return "", fmt.Errorf("%w: longer than %d bytes", ErrUnsafeTag, MaxTagLength)
	case strings.Contains(t, ":"):
		return "", fmt.Errorf("%w: %q contains ':' (metatag or type prefix)", ErrUnsafeTag, clip(t))
	case strings.HasPrefix(t, "-") || strings.HasPrefix(t, "~") || strings.HasPrefix(t, "+"):
		return "", fmt.Errorf("%w: %q starts with an operator", ErrUnsafeTag, clip(t))
	case !plainTag.MatchString(t):
		return "", fmt.Errorf("%w: %q is not a plain tag name", ErrUnsafeTag, clip(t))
	case metatags[t]:
		return "", fmt.Errorf("%w: %q is a reserved name", ErrUnsafeTag, t)
	case strings.Trim(t, "_.") == "":
		return "", fmt.Errorf("%w: %q has no name characters", ErrUnsafeTag, t)
	}
	return t, nil
}

func clip(s string) string {
	if len(s) > 40 {
		return s[:40] + "..."
	}
	return s
}

// tagSet builds a set from tags.
func tagSet(tags []string) map[string]bool {
	m := make(map[string]bool, len(tags))
	for _, t := range tags {
		m[t] = true
	}
	return m
}

// sameSet reports whether a and b contain the same tags.
func sameSet(a, b []string) bool {
	sa, sb := tagSet(a), tagSet(b)
	if len(sa) != len(sb) {
		return false
	}
	for t := range sa {
		if !sb[t] {
			return false
		}
	}
	return true
}
