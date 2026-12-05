package acceptance

// HTTP client helpers shared by the stack and fault tests.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/sukanemoero/booeluo/internal/modules/embedding/mock"
)

// apiClient talks to one api base URL with a bearer token.
type apiClient struct {
	t     *testing.T
	base  string
	token string
	admin string
	hc    *http.Client
}

func newAPIClient(t *testing.T, base, clientToken, adminToken string) *apiClient {
	return &apiClient{t: t, base: strings.TrimRight(base, "/"), token: clientToken, admin: adminToken,
		hc: &http.Client{Timeout: 30 * time.Second}}
}

type response struct {
	code int
	body []byte
}

type jobView struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Asset struct {
		ID       string `json:"id"`
		Revision int    `json:"revision"`
	} `json:"asset"`
	LastEventSeq int64 `json:"last_event_seq"`
	Steps        []struct {
		Name    string `json:"name"`
		State   string `json:"state"`
		Attempt int    `json:"attempt"`
		Error   *struct {
			Category string `json:"category"`
			Code     string `json:"code"`
		} `json:"error"`
	} `json:"steps"`
	Result struct {
		Available  bool `json:"available"`
		Embeddings []struct {
			ProfileID         string `json:"profile_id"`
			Dimension         int    `json:"dimension"`
			ProducedByThisJob bool   `json:"produced_by_this_job"`
		} `json:"embeddings"`
	} `json:"result"`
}

// do performs a request; err is returned instead of failing so fault tests
// can observe lost responses.
func (c *apiClient) try(ctx context.Context, method, path, token, contentType string, body []byte, hdr map[string]string) (response, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return response{}, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return response{}, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return response{}, err
	}
	return response{code: resp.StatusCode, body: b}, nil
}

func (c *apiClient) do(method, path, contentType string, body []byte, hdr map[string]string) response {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := c.try(ctx, method, path, c.token, contentType, body, hdr)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	return r
}

// submitFixture posts a fixture job.
func (c *apiClient) submitFixture(key, ref string) response {
	c.t.Helper()
	return c.do("POST", "/v1/jobs", "application/json", []byte(fmt.Sprintf(`{"source_key":%q}`, ref)),
		map[string]string{"Idempotency-Key": key})
}

// upload posts a staged mock upload.
func (c *apiClient) upload(key, contentType string, data []byte) response {
	c.t.Helper()
	return c.do("POST", "/v1/uploads", contentType, data, map[string]string{"Idempotency-Key": key})
}

func parseJob(t *testing.T, r response) jobView {
	t.Helper()
	var j jobView
	if err := json.Unmarshal(r.body, &j); err != nil || j.ID == "" {
		t.Fatalf("job response %d %s: %v", r.code, r.body, err)
	}
	return j
}

func (c *apiClient) job(id string) jobView {
	c.t.Helper()
	r := c.do("GET", "/v1/jobs/"+id, "", nil, nil)
	if r.code != 200 {
		c.t.Fatalf("GET job %s = %d %s", id, r.code, r.body)
	}
	return parseJob(c.t, r)
}

// waitJob polls the snapshot until the job reaches a terminal state.
func (c *apiClient) waitJob(id string, timeout time.Duration) jobView {
	c.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		j := c.job(id)
		switch j.State {
		case "succeeded", "failed", "canceled", "superseded":
			return j
		}
		if time.Now().After(deadline) {
			c.t.Fatalf("job %s still %s after %s", id, j.State, timeout)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

type sseEvent struct {
	id    int64
	event string
	data  string
}

// readSSE reads events from an open stream until stop returns true, the
// stream ends or ctx is done.
func readSSE(body io.Reader, stop func(sseEvent) bool) []sseEvent {
	br := bufio.NewReader(body)
	var out []sseEvent
	var cur sseEvent
	has := false
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return out
		}
		line = strings.TrimSuffix(line, "\n")
		if line == "" {
			if has {
				out = append(out, cur)
				if stop(cur) {
					return out
				}
			}
			cur, has = sseEvent{}, false
			continue
		}
		k, v, _ := strings.Cut(line, ": ")
		switch k {
		case "id":
			cur.id, _ = strconv.ParseInt(v, 10, 64)
			has = true
		case "event":
			cur.event = v
			has = true
		case "data":
			cur.data = v
		}
	}
}

// openSSE opens the job's event stream, optionally resuming after lastID.
func (c *apiClient) openSSE(ctx context.Context, id string, lastID int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", c.base+"/v1/jobs/"+id+"/events", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if lastID > 0 {
		req.Header.Set("Last-Event-ID", strconv.FormatInt(lastID, 10))
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("event stream = %d", resp.StatusCode)
	}
	return resp, nil
}

// followSSE reads the whole stream of a job until `end`, reconnecting with
// Last-Event-ID after every `reconnectEvery` events (0: never). It returns
// the job events (without `end`) and fails on a skipped or repeated id.
func (c *apiClient) followSSE(id string, reconnectEvery int, timeout time.Duration) []sseEvent {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var all []sseEvent
	var last int64
	reconnects := 0
	for {
		resp, err := c.openSSE(ctx, id, last)
		if err != nil {
			c.t.Fatalf("open SSE (after %d): %v", last, err)
		}
		n := 0
		ended := false
		evs := readSSE(resp.Body, func(ev sseEvent) bool {
			if ev.event == "end" {
				ended = true
				return true
			}
			n++
			return reconnectEvery > 0 && n >= reconnectEvery
		})
		resp.Body.Close()
		for _, ev := range evs {
			if ev.event == "end" {
				continue
			}
			if ev.event == "reset" {
				c.t.Fatalf("unexpected reset after %d", last)
			}
			if ev.id != last+1 {
				c.t.Fatalf("event id %d after %d (skipped or repeated)", ev.id, last)
			}
			last = ev.id
			all = append(all, ev)
		}
		if ended {
			if reconnectEvery > 0 {
				c.t.Logf("SSE: %d events over %d reconnects", len(all), reconnects)
			}
			return all
		}
		if ctx.Err() != nil {
			c.t.Fatalf("SSE did not end within %s (%d events)", timeout, len(all))
		}
		reconnects++
	}
}

// pngImage returns a small deterministic PNG whose pixels depend on seed.
func pngImage(t *testing.T, seed int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: uint8(seed*37 + x*11), G: uint8(seed*13 + y*7), B: uint8(seed + x*y), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// ppmImage returns a small deterministic binary PPM whose pixels depend on
// seed.
func ppmImage(seed int) []byte {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "P6\n4 4\n255\n")
	for i := 0; i < 16; i++ {
		buf.Write([]byte{byte(seed*31 + i), byte(seed*7 + i*3), byte(seed + i*5)})
	}
	return buf.Bytes()
}

// expectedVector is the deterministic mock embedding of data.
func expectedVector(t *testing.T, data []byte) []float32 {
	t.Helper()
	e, err := mock.New(mock.Profile())
	if err != nil {
		t.Fatal(err)
	}
	v, err := e.Embed(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// storedVectors returns the effective embeddings stored for an asset.
func storedVectors(t *testing.T, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, assetID string) [][]float32 {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rows, err := q.Query(ctx, "SELECT embedding::text FROM embeddings WHERE asset_id = $1", assetID)
	if err != nil {
		t.Fatal(err)
	}
	texts, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	var out [][]float32
	for _, s := range texts {
		var v []float32
		for _, f := range strings.Split(strings.Trim(s, "[]"), ",") {
			x, err := strconv.ParseFloat(strings.TrimSpace(f), 32)
			if err != nil {
				t.Fatalf("parse vector %q: %v", s, err)
			}
			v = append(v, float32(x))
		}
		out = append(out, v)
	}
	return out
}

// assertVector checks that the asset has exactly one stored embedding equal
// to the mock embedding of data.
func assertVector(t *testing.T, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, assetID string, data []byte) {
	t.Helper()
	got := storedVectors(t, q, assetID)
	want := expectedVector(t, data)
	if len(got) != 1 {
		t.Fatalf("asset %s has %d embeddings, want 1", assetID, len(got))
	}
	if len(got[0]) != len(want) {
		t.Fatalf("dimension %d, want %d", len(got[0]), len(want))
	}
	for i := range want {
		if got[0][i] != want[i] {
			t.Fatalf("vector[%d] = %v, want %v (stored %v, expected %v)", i, got[0][i], want[i], got[0], want)
		}
	}
}
