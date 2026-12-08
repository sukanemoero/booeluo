package writeback

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// ExportRow is one exported proposal (no credentials, no image data).
type ExportRow struct {
	ID            string   `json:"id"`
	Instance      string   `json:"booru_instance"`
	PostID        int64    `json:"post_id"`
	AssetID       string   `json:"asset_id"`
	AssetRevision int      `json:"asset_revision"`
	Domain        Domain   `json:"domain"`
	Op            Op       `json:"op"`
	Tag           string   `json:"tag"`
	State         State    `json:"state"`
	PolicyVersion string   `json:"policy_version"`
	SnapshotID    string   `json:"snapshot_id,omitempty"`
	ExpectedTags  []string `json:"expected_tags"`
	CreatedAt     string   `json:"created_at"`
}

// ExportFormats.
const (
	FormatJSON = "json"
	FormatCSV  = "csv"
)

// Export writes the proposals selected by f (default: proposed and
// approved) as JSON (an object with a "proposals" array) or CSV. Export is
// available in every mode except off and dry_run.
func (s *Service) Export(ctx context.Context, w io.Writer, format string, f ProposalFilter) (int, error) {
	if !s.opts.Mode.Persists() {
		return 0, ErrDisabled
	}
	if format != FormatJSON && format != FormatCSV {
		return 0, fmt.Errorf("%w: format must be json or csv", ErrInvalidArgument)
	}
	if len(f.States) == 0 {
		f.States = []State{StateProposed, StateApproved}
	}
	ps, err := s.Proposals(ctx, f)
	if err != nil {
		return 0, err
	}
	rows := make([]ExportRow, len(ps))
	for i, p := range ps {
		rows[i] = ExportRow{ID: p.ID, Instance: p.Post.Instance, PostID: p.Post.PostID, AssetID: p.AssetID,
			AssetRevision: p.AssetRevision, Domain: p.Domain, Op: p.Op, Tag: p.Tag, State: p.State,
			PolicyVersion: p.PolicyVersion, SnapshotID: p.SnapshotID, ExpectedTags: p.ExpectedTags,
			CreatedAt: p.CreatedAt.UTC().Format(time.RFC3339Nano)}
		if rows[i].ExpectedTags == nil {
			rows[i].ExpectedTags = []string{}
		}
	}
	if format == FormatJSON {
		return len(rows), json.NewEncoder(w).Encode(map[string]any{"proposals": rows})
	}
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "booru_instance", "post_id", "asset_id", "asset_revision", "domain", "op", "tag",
		"state", "policy_version", "snapshot_id", "expected_tags", "created_at"})
	for _, r := range rows {
		_ = cw.Write([]string{r.ID, csvSafe(r.Instance), strconv.FormatInt(r.PostID, 10), r.AssetID,
			strconv.Itoa(r.AssetRevision), string(r.Domain), string(r.Op), csvSafe(r.Tag), string(r.State),
			csvSafe(r.PolicyVersion), r.SnapshotID, csvSafe(strings.Join(r.ExpectedTags, " ")), r.CreatedAt})
	}
	cw.Flush()
	return len(rows), cw.Error()
}

// csvSafe neutralises spreadsheet formula prefixes.
func csvSafe(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}
