// Package booru defines the narrow port between Processing and a Booru
// (Moebooru) instance: authenticated upload of a bounded image, verification
// of the result, post reads, and authorized reads of a stored original.
//
// The contract follows the behavior verified against the pinned Moebooru
// revision (P1 B2 spike, upstream fc5b4e2810d799075cfc28b350d6a819ea8f3100):
//
//   - Upload is synchronous; success returns the new post ID. The response
//     carries no hash, so callers verify the stored content by reading the
//     post (MD5) and the original bytes back.
//   - A duplicate (same stored MD5) is answered with the existing post ID
//     and, upstream, merges the submitted tags into that post. Callers that
//     retry an upload therefore send no tags (UploadRequest.Tags empty).
//   - Upstream has no idempotency key. A timeout or lost response after the
//     body was sent may still create the post, and a lookup immediately
//     afterwards may not see it yet: such outcomes are ErrUncertain, never a
//     safe retry.
//   - JPEG metadata segments may be stripped before storage, so the stored
//     MD5/SHA-256 can differ from the submitted bytes.
//   - Originals are static files that upstream does not access-control; the
//     adapter only reads them from the configured internal endpoint.
//
// The adapter never sends a source URL for the Booru to download, never
// deletes posts and never writes tags outside an upload.
package booru

import (
	"context"
	"errors"
	"io"
	"time"
)

// InstanceID is the stable logical identity of a Booru collection
// (configuration booru.instance_id). It does not change when the endpoint
// changes; external post IDs are only unique within one instance.
type InstanceID string

// PostRef identifies a post within an instance.
type PostRef struct {
	Instance InstanceID
	PostID   int64
}

// Rating is the Booru content rating.
type Rating string

// Ratings accepted by Moebooru.
const (
	RatingSafe         Rating = "s"
	RatingQuestionable Rating = "q"
	RatingExplicit     Rating = "e"
)

// UploadRequest is one upload of a bounded, already validated image.
type UploadRequest struct {
	// Body yields exactly Size bytes. The adapter enforces its own
	// configured maximum independently of Size.
	Body io.Reader
	Size int64
	// Filename is sent as the multipart file name (no path; the Booru
	// detects the type from content).
	Filename string
	// Tags are sent only on a first attempt; a retry of a possibly sent
	// upload must leave them empty (duplicates merge tags upstream).
	Tags   []string
	Rating Rating
	// Source is an attribution string stored on the post. It is never a
	// URL for the Booru to fetch: the file is always sent.
	Source string
}

// UploadResult is a confirmed upload.
type UploadResult struct {
	PostID int64
	// Duplicate is true when the Booru answered that a post with the same
	// stored content already exists (PostID is that post).
	Duplicate bool
}

// PostStatus is the Booru post status.
type PostStatus string

// Post statuses reported by Moebooru.
const (
	PostActive  PostStatus = "active"
	PostPending PostStatus = "pending"
	PostFlagged PostStatus = "flagged"
	PostDeleted PostStatus = "deleted"
)

// Post is the source-backed metadata of one post, as reported by the Booru.
type Post struct {
	ID int64
	// MD5 is the lower-case hex MD5 of the stored original as reported by
	// the Booru (equal to the bytes it serves; not the submitted bytes).
	MD5      string
	FileSize int64
	FileExt  string
	// FileURL is the original's URL as reported (often relative); empty for
	// deleted posts. Use OpenOriginal to read it.
	FileURL string
	Width   int
	Height  int
	Rating  Rating
	Status  PostStatus
	// Tags are the post's tags in Booru order (space separated upstream).
	Tags   []string
	Source string
	// Change is the Booru change sequence (bumped by tag, rating and status
	// edits; not by source-only edits).
	Change    int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Client is the consumer-side port implemented by the Moebooru adapter and
// a deterministic mock. Every method is bounded by the adapter's configured
// timeouts and size limits as well as by ctx.
type Client interface {
	// Instance is the configured stable collection identity.
	Instance() InstanceID
	// Probe checks availability and authentication without side effects.
	Probe(ctx context.Context) error
	// Upload sends one image. Outcomes: UploadResult (new or duplicate),
	// or an error classified by the Err* values below. An error that may
	// hide a created post is ErrUncertain.
	Upload(ctx context.Context, req UploadRequest) (UploadResult, error)
	// FindByMD5 returns the posts whose stored MD5 equals md5 (lower-case
	// hex), including deleted ones. Empty without error when none exists.
	// A negative answer right after an uncertain upload is not proof that
	// no post will appear.
	FindByMD5(ctx context.Context, md5 string) ([]Post, error)
	// GetPosts returns the listed posts (deleted ones included; missing IDs
	// are absent from the result). At most MaxPostsPerRequest IDs.
	GetPosts(ctx context.Context, ids []int64) ([]Post, error)
	// GetPostMetadata returns the listed posts like GetPosts together with
	// the tag types the Booru reports for their tags (Moebooru:
	// post.json?api_version=2&include_tags=1 → "tags": {name: type}). Types
	// are passed through exactly as reported (e.g. general, artist,
	// copyright, character, circle, faults); a tag the Booru did not type is
	// absent from the map — never inferred. Moebooru serves the types from
	// its cache (up to a day old), so a type may lag a recent change.
	GetPostMetadata(ctx context.Context, ids []int64) ([]Post, TagTypes, error)
	// OpenOriginal streams the stored original of p from the configured
	// internal endpoint, at most the adapter's maximum original size.
	OpenOriginal(ctx context.Context, p Post) (io.ReadCloser, error)
}

// TagTypes maps a tag to the type name the Booru reported for it.
type TagTypes map[string]string

// MaxPostsPerRequest bounds GetPosts.
const MaxPostsPerRequest = 100

// Error classes. Adapter errors wrap exactly one of them (errors.Is) and
// never include credentials, request bodies or full URLs with secrets.
var (
	// ErrInvalidInput: the Booru rejected the request as invalid (bad type,
	// empty file, validation errors) before creating anything. Permanent.
	ErrInvalidInput = errors.New("booru: invalid input")
	// ErrUnauthorized: missing or rejected credentials, or insufficient
	// account level. Permanent until reconfigured.
	ErrUnauthorized = errors.New("booru: unauthorized")
	// ErrNotFound: the requested post or original does not exist (an HTTP
	// 404 is not proof of deletion).
	ErrNotFound = errors.New("booru: not found")
	// ErrUnavailable: the Booru could not be reached or failed before the
	// request could have had an effect (connection refused, DNS, TLS
	// handshake, 5xx on a read). Transient.
	ErrUnavailable = errors.New("booru: unavailable")
	// ErrThrottled: the account hit an upstream rate limit (Moebooru 421).
	// Transient; nothing was created.
	ErrThrottled = errors.New("booru: throttled")
	// ErrUncertain: an upload whose request body may have reached the
	// Booru but whose outcome is unknown (timeout or connection loss after
	// sending, 5xx on upload, malformed success response). The post may
	// exist now or appear later. Never retry blindly.
	ErrUncertain = errors.New("booru: outcome uncertain")
	// ErrUnsupported: the instance does not support the operation or
	// returned an unexpected response format.
	ErrUnsupported = errors.New("booru: unsupported")
	// ErrTooLarge: a request or response exceeded a configured limit.
	ErrTooLarge = errors.New("booru: too large")
	// ErrPreconditionFailed: the writeback guard refused a conditional
	// update because the post's tags differed from the expected set
	// (nothing applied).
	ErrPreconditionFailed = errors.New("booru: precondition failed")
)
