// Package artifactfs is the Processing-owned, content-addressed file store
// of derived image artifacts (preprocessing outputs). A storage reference
// is "<first two hex digits>/<sha256 hex>.<ext>", relative to the root; the
// bytes are addressed by their own digest, so writing the same derivative
// twice is a no-op and a reference can never point at different bytes.
// All access goes through os.Root (no traversal, no symlink escape).
// Files are written to a temporary name, synced and renamed.
package artifactfs

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
)

// Store is an artifact directory.
type Store struct {
	root *os.Root
}

// Open opens (and must find) the artifact root directory.
func Open(dir string) (*Store, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("artifactfs: %w", err)
	}
	return &Store{root: r}, nil
}

// Close releases the root.
func (s *Store) Close() error { return s.root.Close() }

// ErrDigestMismatch reports stored bytes that no longer hash to their
// content-addressed reference.
var ErrDigestMismatch = errors.New("artifactfs: artifact does not match its digest")

var refRe = regexp.MustCompile(`^([0-9a-f]{2})/([0-9a-f]{64})\.(jpg|png|webp)$`)

// Ext returns the file extension of a supported media type.
func Ext(mediaType string) (string, error) {
	switch mediaType {
	case "image/jpeg":
		return "jpg", nil
	case "image/png":
		return "png", nil
	case "image/webp":
		return "webp", nil
	}
	return "", fmt.Errorf("artifactfs: unsupported media type %q", mediaType)
}

// Put stores data and returns its reference.
func (s *Store) Put(data []byte, mediaType string) (string, error) {
	ext, err := Ext(mediaType)
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", errors.New("artifactfs: empty artifact")
	}
	sum := sha256.Sum256(data)
	h := hex.EncodeToString(sum[:])
	dir, ref := h[:2], h[:2]+"/"+h+"."+ext
	if got, err := s.Read(ref, int64(len(data))); err == nil && len(got) == len(data) {
		return ref, nil
	}
	if err := s.root.Mkdir(dir, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("artifactfs: %w", err)
	}
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	tmp := dir + "/.tmp-" + hex.EncodeToString(rnd[:])
	f, err := s.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return "", fmt.Errorf("artifactfs: %w", err)
	}
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = s.root.Rename(tmp, ref)
	}
	if werr != nil {
		_ = s.root.Remove(tmp)
		return "", fmt.Errorf("artifactfs: %w", werr)
	}
	return ref, nil
}

// Read returns the bytes of ref (at most max bytes) after checking that
// they still hash to the reference.
func (s *Store) Read(ref string, max int64) ([]byte, error) {
	m := refRe.FindStringSubmatch(ref)
	if m == nil || m[1] != m[2][:2] {
		return nil, fmt.Errorf("artifactfs: invalid reference %q", ref)
	}
	f, err := s.root.Open(ref)
	if err != nil {
		return nil, fmt.Errorf("artifactfs: %w", err)
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("artifactfs: %s is not a regular file", ref)
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, fmt.Errorf("artifactfs: %w", err)
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("artifactfs: %s exceeds %d bytes", ref, max)
	}
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != m[2] {
		return nil, fmt.Errorf("%w: %s", ErrDigestMismatch, ref)
	}
	return b, nil
}
