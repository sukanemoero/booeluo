package booru

// Browse port (S7a BFF): ordinary Booru reads and the few edits the pinned
// upstream supports, for the API's /v1/booru routes. Separate from Client
// on purpose: Client is the storage path (upload, verify, metadata) and
// never edits; only the API's BFF, behind its edit policy, holds an Editor.

import (
	"context"
	"io"
	"time"
)

// BrowsePost is a post with the display fields of the upstream API.
type BrowsePost struct {
	Post
	Score          int
	ParentID       int64 // 0: none
	HasChildren    bool
	IsHeld         bool
	IsRatingLocked bool
	// Media URLs as reported (often relative; empty when absent, e.g. for
	// deleted posts). Read them only through OpenMedia.
	SampleURL     string
	PreviewURL    string
	SampleWidth   int
	SampleHeight  int
	PreviewWidth  int
	PreviewHeight int
}

// PostQuery is one page of a native tag search. Tags is passed upstream
// unchanged (callers validate it); Page is 1-based.
type PostQuery struct {
	Tags  string
	Page  int
	Limit int
}

// PostPage is a page of posts. HasMore is computed by reading one extra
// post (upstream reports no total in JSON).
type PostPage struct {
	Posts   []BrowsePost
	HasMore bool
}

// Tag is one tag of the tag index.
type Tag struct {
	ID        int64
	Name      string
	Count     int
	Type      string
	Ambiguous bool
}

// TagQuery is a tag index query: name prefix, order (count, name, date).
type TagQuery struct {
	Prefix string
	Order  string
	Limit  int
}

// Pool is a pool's metadata.
type Pool struct {
	ID          int64
	Name        string
	Description string
	PostCount   int
	IsPublic    bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// MediaVariant names a post's media file.
type MediaVariant string

// Media variants.
const (
	MediaOriginal MediaVariant = "original"
	MediaSample   MediaVariant = "sample"
	MediaPreview  MediaVariant = "preview"
)

// Valid reports whether v is a known variant.
func (v MediaVariant) Valid() bool {
	return v == MediaOriginal || v == MediaSample || v == MediaPreview
}

// Browser reads a Booru instance for the BFF. Every method is bounded by
// the adapter's timeouts and size limits.
type Browser interface {
	Instance() InstanceID
	SearchPosts(ctx context.Context, q PostQuery) (PostPage, error)
	// GetPost returns the post (deleted ones included) and its tag types;
	// ErrNotFound when absent.
	GetPost(ctx context.Context, id int64) (BrowsePost, TagTypes, error)
	Tags(ctx context.Context, q TagQuery) ([]Tag, error)
	Pools(ctx context.Context, query string, page int) ([]Pool, error)
	// Pool returns the pool and one page of its posts in pool order.
	Pool(ctx context.Context, id int64, page, limit int) (Pool, PostPage, error)
	// FavoritedBy returns the account names that favorited the post.
	FavoritedBy(ctx context.Context, id int64) ([]string, error)
	// OpenMedia streams a media file of p from the configured endpoint
	// (same origin, no credentials, bounded). ErrNotFound when p has no
	// such file.
	OpenMedia(ctx context.Context, p BrowsePost, v MediaVariant) (io.ReadCloser, error)
}

// PostEdit is one authorized edit. Tags are deltas (merge semantics:
// tags not named are preserved). ExpectedTags, when non-nil, is sent as the
// writeback guard precondition (guarded Booru only).
type PostEdit struct {
	AddTags      []string
	RemoveTags   []string
	Rating       Rating
	Source       *string
	ExpectedTags []string
	// TouchTags sends an empty tag delta when no tag changes, so a guarded
	// Booru checks ExpectedTags for a rating/source-only edit.
	TouchTags bool
}

// Editor performs the edits the pinned upstream supports. Outcomes:
// ErrPreconditionFailed (guard refused, nothing applied), ErrUnauthorized,
// ErrNotFound, ErrInvalidInput (refused), ErrUncertain (may have been
// applied: re-read, never resend blindly).
type Editor interface {
	UpdatePost(ctx context.Context, id int64, e PostEdit) error
	// DeletePost soft-deletes (status deleted); never permanent.
	DeletePost(ctx context.Context, id int64, reason string) error
	// GuardVersion is the advertised writeback guard version (0: none).
	GuardVersion(ctx context.Context) (int, error)
	// VerifyGuard actively verifies the guard's precondition on post id.
	VerifyGuard(ctx context.Context, id int64) error
}
