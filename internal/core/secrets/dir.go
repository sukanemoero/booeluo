package secrets

import (
	"fmt"
	"os"
	"regexp"
	"syscall"
)

// keyRe is a secret directory key: a plain file name that does not start
// with a dot, so the "..data" / "..<timestamp>" entries of a Kubernetes
// Secret volume, "." and ".." can never be requested, and no path separator.
var keyRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,252}$`)

// ReadDirKey reads key from the secret directory dir (one file per key, as
// Compose secrets/bind mounts, CloudNativePG and Kubernetes Secret volumes
// provide), failing when the content exceeds limit bytes.
//
// The read is confined to dir (os.Root): symbolic links are followed only
// while they stay inside dir, which supports the Kubernetes layout
// (key -> ..data/key, ..data -> ..<timestamp>/) and rejects links that
// escape it (absolute targets or ".." beyond the directory). The final
// target must be a regular file. A missing key returns an error matching
// fs.ErrNotExist. Errors name the directory and key, never content.
func ReadDirKey(dir, key string, limit int) ([]byte, error) {
	if !keyRe.MatchString(key) {
		return nil, fmt.Errorf("secret directory key %q is not a plain file name", key)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		// Not wrapped: a missing directory must never look like a missing
		// (optional) key.
		return nil, fmt.Errorf("secret directory: %v", err)
	}
	defer root.Close()
	// O_NONBLOCK: opening a FIFO or device never blocks; the opened
	// descriptor is then checked (no check/use race).
	f, err := root.OpenFile(key, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("secret directory %s: key %s: %w", dir, key, err)
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("secret directory %s: key %s is not a regular file", dir, key)
	}
	return readLimited(f, fmt.Sprintf("secret directory %s: key %s", dir, key), limit)
}
