package moebooru_test

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	_ "image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeBooru emulates the verified upstream behavior of the endpoints the
// adapter uses (pinned Moebooru fc5b4e28): create.json (200/423 with tag
// merge, 403 on bad credentials), post.json (md5:/id:/deleted:all, 403
// with an empty body on a bad key; api_version=2 with include_tags=1 wraps
// the posts as {"posts":[…],"tags":{name: type}}) and /data originals.
type fakeBooru struct {
	t        *testing.T
	user     string
	key      string
	mu       sync.Mutex
	posts    map[int64]*fakePost
	byMD5    map[string]int64
	next     int64
	change   int64
	requests []fakeRequest
	srv      *httptest.Server
	// tagTypes overrides the type reported for a tag (default general;
	// "" is reported as null, like a type value upstream cannot name).
	tagTypes map[string]string
}

type fakePost struct {
	id      int64
	md5     string
	tags    []string
	rating  string
	source  string
	data    []byte
	w, h    int
	deleted bool
	change  int64
	created int64
}

type fakeRequest struct {
	method, path, rawQuery string
	form                   map[string]string
	fileName               string
	fileBytes              int
}

func newFakeBooru(t *testing.T, user, key string) *fakeBooru {
	f := &fakeBooru{t: t, user: user, key: key, posts: map[int64]*fakePost{}, byMD5: map[string]int64{}, next: 1,
		tagTypes: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeBooru) record(r fakeRequest) {
	f.mu.Lock()
	f.requests = append(f.requests, r)
	f.mu.Unlock()
}

func (f *fakeBooru) reqs() []fakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

// auth mirrors ApplicationController#set_current_user: username+api_key
// given but wrong → 403 empty body; absent → anonymous.
func (f *fakeBooru) auth(w http.ResponseWriter, r *http.Request) (ok, anonymous bool) {
	u, k := r.FormValue("username"), r.FormValue("api_key")
	if u == "" || k == "" {
		return true, true
	}
	if u != f.user || k != f.key {
		w.WriteHeader(http.StatusForbidden)
		return false, false
	}
	return true, false
}

func (f *fakeBooru) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/post/create.json":
		f.create(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/post.json":
		f.index(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/data/image/"):
		f.record(fakeRequest{method: r.Method, path: r.URL.Path, rawQuery: r.URL.RawQuery})
		if r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			f.t.Errorf("original request carries parameters or credentials")
		}
		f.mu.Lock()
		var data []byte
		for _, p := range f.posts {
			if strings.HasSuffix(r.URL.Path, "/"+p.md5+".png") {
				data = p.data
			}
		}
		f.mu.Unlock()
		if data == nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeBooru) create(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		w.WriteHeader(420)
		_, _ = io.WriteString(w, `{"success":false,"reason":"bad form"}`)
		return
	}
	rec := fakeRequest{method: r.Method, path: r.URL.Path, rawQuery: r.URL.RawQuery, form: map[string]string{}}
	for k, v := range r.MultipartForm.Value {
		rec.form[k] = v[0]
	}
	file, hdr, ferr := r.FormFile("post[file]")
	var data []byte
	if ferr == nil {
		data, _ = io.ReadAll(file)
		rec.fileName, rec.fileBytes = hdr.Filename, len(data)
	}
	f.record(rec)
	if _, ok := r.MultipartForm.Value["md5"]; ok {
		f.t.Errorf("md5= sent")
	}
	ok, anon := f.auth(w, r)
	if !ok {
		return
	}
	if anon {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"success":false,"reason":"access denied"}`)
		return
	}
	if len(data) == 0 {
		w.WriteHeader(420)
		_, _ = io.WriteString(w, `{"success":false,"reason":"No file received"}`)
		return
	}
	sum := md5.Sum(data)
	h := hex.EncodeToString(sum[:])
	tags := strings.Fields(strings.ToLower(r.FormValue("post[tags]")))
	f.mu.Lock()
	defer f.mu.Unlock()
	if id, ok := f.byMD5[h]; ok {
		p := f.posts[id]
		if len(tags) > 0 {
			merged := slices.Clone(p.tags)
			for _, t := range tags {
				if !slices.Contains(merged, t) {
					merged = append(merged, t)
				}
			}
			slices.Sort(merged)
			p.tags = merged
			f.change++
			p.change = f.change
		}
		w.WriteHeader(423)
		fmt.Fprintf(w, `{"location":"http://booru/post/show/%d","post_id":%d,"success":false,"reason":"Post already exists"}`, id, id)
		return
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		w.WriteHeader(420)
		_, _ = io.WriteString(w, `{"success":false,"reason":"File is an invalid content type: "}`)
		return
	}
	id := f.next
	f.next++
	f.change++
	if len(tags) == 0 {
		tags = []string{"tagme"}
	}
	slices.Sort(tags)
	rating := r.FormValue("post[rating]")
	if rating == "" {
		rating = "q"
	}
	f.posts[id] = &fakePost{id: id, md5: h, tags: tags, rating: rating, source: r.FormValue("post[source]"), data: data,
		w: cfg.Width, h: cfg.Height, change: f.change, created: time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC).Unix() + id}
	f.byMD5[h] = id
	fmt.Fprintf(w, `{"post_id":%d,"location":"http://booru/post/show/%d","success":true}`, id, id)
}

func (f *fakeBooru) index(w http.ResponseWriter, r *http.Request) {
	f.record(fakeRequest{method: r.Method, path: r.URL.Path, rawQuery: r.URL.RawQuery})
	if ok, _ := f.auth(w, r); !ok {
		return
	}
	var md5s string
	var ids []int64
	all := false
	for _, tok := range strings.Fields(r.FormValue("tags")) {
		switch {
		case strings.HasPrefix(tok, "md5:"):
			md5s = tok[4:]
		case strings.HasPrefix(tok, "id:"):
			for _, s := range strings.Split(tok[3:], ",") {
				n, _ := strconv.ParseInt(s, 10, 64)
				ids = append(ids, n)
			}
		case tok == "deleted:all":
			all = true
		}
	}
	limit, _ := strconv.Atoi(r.FormValue("limit"))
	if limit <= 0 {
		limit = 40
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for id := f.next - 1; id >= 1 && len(out) < limit; id-- {
		p, ok := f.posts[id]
		if !ok || (p.deleted && !all) || (md5s != "" && p.md5 != md5s) || (ids != nil && !slices.Contains(ids, id)) {
			continue
		}
		m := map[string]any{"id": p.id, "tags": strings.Join(p.tags, " "), "created_at": p.created, "updated_at": p.created + 1,
			"change": p.change, "source": p.source, "md5": p.md5, "file_size": len(p.data), "file_ext": "png",
			"rating": p.rating, "status": "active", "width": p.w, "height": p.h, "creator_id": 2, "score": 0,
			"preview_url": "/data/preview/x.jpg", "is_held": false}
		if p.deleted {
			m["status"] = "deleted"
		} else {
			m["file_url"] = "/data/image/" + p.md5[:2] + "/" + p.md5[2:4] + "/" + p.md5 + ".png"
		}
		out = append(out, m)
	}
	if out == nil {
		out = []map[string]any{}
	}
	if r.FormValue("api_version") != "2" {
		_ = json.NewEncoder(w).Encode(out)
		return
	}
	doc := map[string]any{"posts": out}
	if r.FormValue("include_tags") == "1" {
		types := map[string]any{}
		for _, m := range out {
			for _, tg := range strings.Fields(m["tags"].(string)) {
				ty, ok := f.tagTypes[tg]
				switch {
				case !ok:
					types[tg] = "general"
				case ty == "":
					types[tg] = nil
				default:
					types[tg] = ty
				}
			}
		}
		doc["tags"] = types
	}
	_ = json.NewEncoder(w).Encode(doc)
}
