package booru

import (
	"bufio"
	"bytes"
	"crypto/md5"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Live checks against a running, disposable deployment (never started or
// removed here). Variables:
//
//	BOOELUO_BOORU_LIVE=1
//	BOOELUO_BOORU_LIVE_PROJECT    Compose project (booeluo-<name>, never "booeluo")
//	BOOELUO_BOORU_LIVE_URL        Moebooru base URL (loopback publish), e.g. http://127.0.0.1:57010
//	BOOELUO_SECRETS_DIR           secrets directory of the project (admin password, service API key)
//	BOOELUO_BOORU_LIVE_DB_SERVICE postgres | postgres-booru (server of the moebooru database)
//	BOOELUO_BOORU_LIVE_DB_ADMIN   its administrative role (inspection only: user counts, schemas)
//	BOOELUO_BOORU_LIVE_STATE      optional file: posts uploaded by earlier runs are re-verified
//	                              (persistence across restart/recreation) and new ones appended
//	BOOELUO_BOORU_LIVE_ADMIN / _SERVICE  account names (default booeluo_admin / booeluo_service)
type live struct {
	t                     *testing.T
	project, base, engine string
	dbContainer, dbAdmin  string
	adminName, adminPW    string
	svcName, apiKey       string
	app                   string
}

func newLive(t *testing.T) *live {
	t.Helper()
	if os.Getenv("BOOELUO_BOORU_LIVE") != "1" {
		t.Skip("set BOOELUO_BOORU_LIVE=1 (and the BOOELUO_BOORU_LIVE_* variables) to run the live checks")
	}
	project := os.Getenv("BOOELUO_BOORU_LIVE_PROJECT")
	if !strings.HasPrefix(project, "booeluo-") {
		t.Fatalf("BOOELUO_BOORU_LIVE_PROJECT=%q: a disposable project named booeluo-<name> is required", project)
	}
	sec := os.Getenv("BOOELUO_SECRETS_DIR")
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(sec, name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(b))
	}
	l := &live{
		t: t, project: project, engine: testEngine(),
		base:        strings.TrimRight(os.Getenv("BOOELUO_BOORU_LIVE_URL"), "/"),
		dbContainer: project + "-" + envOr("BOOELUO_BOORU_LIVE_DB_SERVICE", "postgres") + "-1",
		dbAdmin:     envOr("BOOELUO_BOORU_LIVE_DB_ADMIN", "booeluo_processing"),
		adminName:   envOr("BOOELUO_BOORU_LIVE_ADMIN", "booeluo_admin"),
		svcName:     envOr("BOOELUO_BOORU_LIVE_SERVICE", "booeluo_service"),
		adminPW:     read("moebooru_admin_password"),
		apiKey:      read("moebooru_service_api_key"),
		app:         project + "-moebooru-1",
	}
	if l.base == "" {
		t.Fatal("BOOELUO_BOORU_LIVE_URL is required")
	}
	return l
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

// sql runs a query as the server administrator inside the database
// container (inspection only).
func (l *live) sql(q string) string {
	l.t.Helper()
	out, err := exec.Command(l.engine, "exec", l.dbContainer, "psql", "-X", "-U", l.dbAdmin, "-d", "moebooru", "-Atc", q).Output()
	if err != nil {
		l.t.Fatalf("psql %q: %v", q, err)
	}
	return strings.TrimSpace(string(out))
}

func (l *live) userCount() int {
	n, err := strconv.Atoi(l.sql("SELECT count(*) FROM users"))
	if err != nil {
		l.t.Fatal(err)
	}
	return n
}

func client(jar http.CookieJar) *http.Client {
	return &http.Client{Jar: jar, Timeout: 60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type resp struct {
	code int
	body []byte
	hdr  http.Header
}

func (l *live) do(c *http.Client, method, path string, body io.Reader, ctype string, hdr map[string]string) resp {
	l.t.Helper()
	req, err := http.NewRequest(method, l.base+path, body)
	if err != nil {
		l.t.Fatal(err)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	r, err := c.Do(req)
	if err != nil {
		l.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	return resp{r.StatusCode, b, r.Header}
}

var csrfMeta = regexp.MustCompile(`<meta name="csrf-token" content="([^"]+)"`)

// session opens an anonymous browser session: a session cookie and the
// CSRF token of the login page.
func (l *live) session() (*http.Client, string) {
	l.t.Helper()
	jar, _ := cookiejar.New(nil)
	c := client(jar)
	r := l.do(c, "GET", "/user/login", nil, "", nil)
	m := csrfMeta.FindSubmatch(r.body)
	if r.code != 200 || m == nil {
		l.t.Fatalf("login page: %d, csrf token found=%v", r.code, m != nil)
	}
	u, _ := url.Parse(l.base)
	if len(jar.Cookies(u)) == 0 {
		l.t.Fatal("login page set no session cookie")
	}
	return c, string(m[1])
}

func form(kv ...string) (io.Reader, string) {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Add(kv[i], kv[i+1])
	}
	return strings.NewReader(v.Encode()), "application/x-www-form-urlencoded"
}

// loggedIn reports whether the session is authenticated (user/edit
// redirects anonymous visitors to the login page).
func (l *live) loggedIn(c *http.Client) bool {
	r := l.do(c, "GET", "/user/edit", nil, "", nil)
	return r.code == 200
}

func randName(prefix string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// The CSRF token and session cookie used by the guard matrix are valid:
// with them a login persists in the session; with a forged token it does
// not (Moebooru's null_session forgery protection).
func TestLiveCSRFTokenIsValid(t *testing.T) {
	l := newLive(t)
	c, tok := l.session()
	body, ct := form("authenticity_token", tok, "user[name]", l.adminName, "user[password]", l.adminPW, "url", "/user/home")
	r := l.do(c, "POST", "/user/authenticate", body, ct, nil)
	if r.code != 302 || !l.loggedIn(c) {
		t.Fatalf("login with the page's CSRF token: %d, logged in=%v", r.code, l.loggedIn(c))
	}
	c2, _ := l.session()
	body, ct = form("authenticity_token", "forged"+tok[6:], "user[name]", l.adminName, "user[password]", l.adminPW)
	l.do(c2, "POST", "/user/authenticate", body, ct, nil)
	if l.loggedIn(c2) {
		t.Fatal("a forged CSRF token still produced a logged-in session: the control is meaningless")
	}
}

// Registration is refused for every resolved path and format, with an
// otherwise valid request (real CSRF token and session cookie from the
// login page, valid new name/password), and no account is created.
func TestLiveSignupGuard(t *testing.T) {
	l := newLive(t)
	before := l.userCount()
	type tc struct {
		method, path string
		header       bool // send the token as X-CSRF-Token instead of a form field
		accept       string
	}
	cases := []tc{
		{"POST", "/user/create", false, ""},
		{"POST", "/user/create.json", false, ""},
		{"POST", "/user/create.xml", false, ""},
		{"POST", "/user/create.html", false, ""},
		{"POST", "/user/create", true, "application/json"},
		{"POST", "/user/create.json", true, ""},
		{"POST", "/user/create.js", true, ""},
		{"GET", "/user/signup", false, ""},
		{"POST", "/user/signup", false, ""},
		{"POST", "/user/signup.json", false, ""},
		{"GET", "/user/signup.xml", false, ""},
		{"POST", "/User/Create", false, ""}, // routing is case-sensitive; must not create either
	}
	var names []string
	for _, k := range cases {
		c, tok := l.session()
		name := randName("sg")
		names = append(names, name)
		pw := "Pw" + randName("x")
		var body io.Reader
		ct := ""
		hdr := map[string]string{}
		if k.accept != "" {
			hdr["Accept"] = k.accept
		}
		fields := []string{"user[name]", name, "user[password]", pw, "user[password_confirmation]", pw, "user[email]", name + "@example.invalid"}
		if k.header {
			hdr["X-CSRF-Token"] = tok
		} else {
			fields = append(fields, "authenticity_token", tok)
		}
		path := k.path
		if k.method == "GET" {
			v := url.Values{}
			for i := 0; i+1 < len(fields); i += 2 {
				v.Add(fields[i], fields[i+1])
			}
			path += "?" + v.Encode()
		} else {
			body, ct = form(fields...)
		}
		r := l.do(c, k.method, path, body, ct, hdr)
		ok := r.code == 403
		if k.path == "/User/Create" {
			ok = r.code == 403 || r.code == 404 // not a route: the catch-all 404
		}
		if !ok {
			t.Errorf("%s %s (csrf header=%v): HTTP %d %q, want 403", k.method, k.path, k.header, r.code, truncate(r.body))
		}
		if n := l.sql(fmt.Sprintf("SELECT count(*) FROM users WHERE name_normalized = '%s'", strings.ToLower(name))); n != "0" {
			t.Errorf("%s %s created account %s", k.method, k.path, name)
		}
		t.Logf("%-4s %-20s csrf=%-6s -> HTTP %d %s", k.method, k.path, map[bool]string{true: "header", false: "field"}[k.header], r.code, truncate(r.body))
	}
	// Also with an authenticated (administrator) session and the classic
	// anonymous JSON request of the spike (no token, no cookie).
	c, tok := l.session()
	body, ct := form("authenticity_token", tok, "user[name]", l.adminName, "user[password]", l.adminPW)
	l.do(c, "POST", "/user/authenticate", body, ct, nil)
	name := randName("sa")
	body, ct = form("authenticity_token", tok, "user[name]", name, "user[password]", "abcdef1", "user[password_confirmation]", "abcdef1")
	if r := l.do(c, "POST", "/user/create.json", body, ct, nil); r.code != 403 {
		t.Errorf("logged-in create: %d", r.code)
	}
	body, ct = form("user[name]", name, "user[password]", "abcdef1", "user[password_confirmation]", "abcdef1")
	if r := l.do(client(nil), "POST", "/user/create.json", body, ct, nil); r.code != 403 {
		t.Errorf("anonymous create.json without CSRF: %d", r.code)
	}
	if after := l.userCount(); after != before {
		t.Fatalf("user count %d -> %d", before, after)
	}
	t.Logf("user count unchanged: %d", before)
}

func truncate(b []byte) string {
	s := strings.ReplaceAll(string(b), "\n", " ")
	if len(s) > 80 {
		s = s[:80] + "..."
	}
	return s
}

// Login, the authenticated API and reads keep working.
func TestLiveLoginAndAPI(t *testing.T) {
	l := newLive(t)
	// Login (form) and user/check (API).
	c, tok := l.session()
	body, ct := form("authenticity_token", tok, "user[name]", l.adminName, "user[password]", l.adminPW)
	if r := l.do(c, "POST", "/user/authenticate", body, ct, nil); r.code != 302 || !l.loggedIn(c) {
		t.Fatalf("administrator login: %d", r.code)
	}
	body, ct = form("username", l.adminName, "password", l.adminPW)
	r := l.do(client(nil), "POST", "/user/check.json", body, ct, nil)
	if r.code != 200 || !bytes.Contains(r.body, []byte(`"response":"success"`)) {
		t.Errorf("user/check.json: %d %s", r.code, truncate(r.body))
	}
	// Bad API key: 403, never anonymous.
	if r := l.do(client(nil), "GET", "/post.json?limit=1&username="+l.svcName+"&api_key=wrong", nil, "", nil); r.code != 403 {
		t.Errorf("bad api_key: %d", r.code)
	}
	// Readiness.
	if r := l.do(client(nil), "GET", "/post.json?limit=1", nil, "", nil); r.code != 200 {
		t.Errorf("readiness: %d", r.code)
	}
	l.verifyKnownPosts()

	tag := randName("b2dep_")
	pngBytes := makePNG(t)
	jpgBytes := makeEXIFJPEG(t)
	pngID := l.uploadAndVerify("png", pngBytes, tag, true)
	jpgID := l.uploadAndVerify("jpg", jpgBytes, tag, false)

	// Duplicate: 423 with the existing post id.
	r = l.upload("dup.png", pngBytes, tag+" dup_tag")
	var dup struct {
		Success bool   `json:"success"`
		PostID  int    `json:"post_id"`
		Reason  string `json:"reason"`
	}
	_ = json.Unmarshal(r.body, &dup)
	if r.code != 423 || dup.PostID != pngID || dup.Success {
		t.Errorf("duplicate: HTTP %d %s, want 423 post_id %d", r.code, truncate(r.body), pngID)
	}
	// Tag edit through the API (posts_tags_array_update trigger, tag counts).
	p := l.post(pngID)
	body, ct = form("username", l.svcName, "api_key", l.apiKey, "id", strconv.Itoa(pngID), "post[tags]", tag+" edited_"+tag)
	r = l.do(client(nil), "POST", "/post/update.json", body, ct, nil)
	q := l.post(pngID)
	if r.code != 200 || !strings.Contains(q.Tags, "edited_"+tag) || q.Change <= p.Change {
		t.Errorf("tag edit: HTTP %d tags %q change %d -> %d", r.code, q.Tags, p.Change, q.Change)
	}
	if r := l.do(client(nil), "GET", "/tag.json?name=edited_"+tag, nil, "", nil); !bytes.Contains(r.body, []byte(`"count":1`)) {
		t.Errorf("tag count after edit: %s", truncate(r.body))
	}
	// Authenticated read (api_key on a JSON read).
	r = l.do(client(nil), "GET", "/post.json?tags=id:"+strconv.Itoa(jpgID)+"&username="+l.svcName+"&api_key="+l.apiKey, nil, "", nil)
	if r.code != 200 || !bytes.Contains(r.body, []byte(fmt.Sprintf(`"id":%d`, jpgID))) {
		t.Errorf("authenticated id lookup: %d", r.code)
	}
}

// The service account (level Privileged) is not subject to the Member daily
// upload limit (CONFIG["member_post_limit"] = 16 per day): 17 uploads within
// the test all succeed and are active.
func TestLiveServiceAccountHasNoDailyLimit(t *testing.T) {
	l := newLive(t)
	tag := randName("b2dep_limit_")
	for i := 0; i < 17; i++ {
		r := l.upload(fmt.Sprintf("limit%d.png", i), makePNG(t), tag)
		if r.code != 200 {
			t.Fatalf("upload %d: HTTP %d %s", i+1, r.code, truncate(r.body))
		}
	}
	ps := l.posts(tag + " limit:100")
	active := 0
	for _, p := range ps {
		if p.Status == "active" {
			active++
		}
	}
	if len(ps) != 17 || active != 17 {
		t.Fatalf("%d posts, %d active; want 17 active", len(ps), active)
	}
	t.Logf("17 uploads within a day by %s: all accepted and active", l.svcName)
}

type post struct {
	ID      int    `json:"id"`
	MD5     string `json:"md5"`
	FileURL string `json:"file_url"`
	Status  string `json:"status"`
	Tags    string `json:"tags"`
	Change  int    `json:"change"`
	Size    int    `json:"file_size"`
}

func (l *live) posts(tags string) []post {
	l.t.Helper()
	r := l.do(client(nil), "GET", "/post.json?tags="+url.QueryEscape(tags), nil, "", nil)
	var ps []post
	if r.code != 200 || json.Unmarshal(r.body, &ps) != nil {
		l.t.Fatalf("post.json?tags=%s: %d %s", tags, r.code, truncate(r.body))
	}
	return ps
}

func (l *live) post(id int) post {
	l.t.Helper()
	ps := l.posts("id:" + strconv.Itoa(id))
	if len(ps) != 1 {
		l.t.Fatalf("id:%d -> %d posts", id, len(ps))
	}
	return ps[0]
}

func (l *live) upload(filename string, data []byte, tags string) resp {
	l.t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("username", l.svcName)
	_ = w.WriteField("api_key", l.apiKey)
	_ = w.WriteField("post[tags]", tags)
	_ = w.WriteField("post[rating]", "s")
	fw, _ := w.CreateFormFile("post[file]", filename)
	_, _ = fw.Write(data)
	_ = w.Close()
	return l.do(client(nil), "POST", "/post/create.json", &buf, w.FormDataContentType(), nil)
}

func md5hex(b []byte) string { s := md5.Sum(b); return hex.EncodeToString(s[:]) }

// uploadAndVerify uploads, then reads the post back by id and by stored md5
// and compares the served original's hash with the API md5. identical says
// whether the stored bytes are expected to equal the uploaded bytes.
func (l *live) uploadAndVerify(ext string, data []byte, tags string, identical bool) int {
	l.t.Helper()
	r := l.upload("upload."+ext, data, tags)
	var res struct {
		Success bool `json:"success"`
		PostID  int  `json:"post_id"`
	}
	if r.code != 200 || json.Unmarshal(r.body, &res) != nil || !res.Success {
		l.t.Fatalf("upload %s: %d %s", ext, r.code, truncate(r.body))
	}
	p := l.post(res.PostID)
	sent := md5hex(data)
	if p.Status != "active" {
		l.t.Errorf("post %d status %s, want active (service account level)", p.ID, p.Status)
	}
	if byMD5 := l.posts("md5:" + p.MD5); len(byMD5) != 1 || byMD5[0].ID != p.ID {
		l.t.Errorf("md5:%s lookup: %v", p.MD5, byMD5)
	}
	orig := l.do(client(nil), "GET", p.FileURL, nil, "", nil)
	if orig.code != 200 || md5hex(orig.body) != p.MD5 {
		l.t.Errorf("original %s: HTTP %d md5 %s, API md5 %s", p.FileURL, orig.code, md5hex(orig.body), p.MD5)
	}
	if identical && (p.MD5 != sent || !bytes.Equal(orig.body, data)) {
		l.t.Errorf("%s stored bytes differ from upload (sent %s stored %s)", ext, sent, p.MD5)
	}
	if !identical {
		if p.MD5 == sent {
			l.t.Errorf("%s: expected Moebooru to strip the JPEG comment (stored md5 == uploaded md5)", ext)
		}
		if pre := l.posts("md5:" + sent); len(pre) != 0 {
			l.t.Errorf("pre-strip md5 found a post: %v", pre)
		}
	}
	l.t.Logf("%s post %d: uploaded md5 %s (%d B), stored md5 %s (%d B), served original md5 %s, status %s",
		ext, p.ID, sent, len(data), p.MD5, len(orig.body), md5hex(orig.body), p.Status)
	l.record(p.ID, p.MD5, p.FileURL)
	return p.ID
}

func (l *live) record(id int, sum, fileURL string) {
	path := os.Getenv("BOOELUO_BOORU_LIVE_STATE")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		l.t.Fatal(err)
	}
	defer f.Close()
	fmt.Fprintf(f, "%d %s %s\n", id, sum, fileURL)
}

// verifyKnownPosts re-reads every post recorded by earlier runs.
func (l *live) verifyKnownPosts() {
	path := os.Getenv("BOOELUO_BOORU_LIVE_STATE")
	if path == "" {
		return
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return
	} else if err != nil {
		l.t.Fatal(err)
	}
	defer f.Close()
	n := 0
	s := bufio.NewScanner(f)
	for s.Scan() {
		var id int
		var sum, fileURL string
		if _, err := fmt.Sscan(s.Text(), &id, &sum, &fileURL); err != nil {
			continue
		}
		p := l.post(id)
		orig := l.do(client(nil), "GET", fileURL, nil, "", nil)
		if p.MD5 != sum || orig.code != 200 || md5hex(orig.body) != sum {
			l.t.Errorf("known post %d: md5 %s (want %s), original HTTP %d md5 %s", id, p.MD5, sum, orig.code, md5hex(orig.body))
		}
		n++
	}
	l.t.Logf("re-verified %d posts from earlier runs", n)
}

func makePNG(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	seed := make([]byte, 8)
	_, _ = rand.Read(seed)
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{seed[x%8] ^ uint8(x*4), seed[y%8] ^ uint8(y*5), uint8(x + y), 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// makeEXIFJPEG returns a JPEG with an EXIF APP1 segment (empty IFD0) and a
// COM comment segment; Moebooru runs `jhead -dc -di -dx -dt` before
// hashing, which removes the comment.
func makeEXIFJPEG(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	seed := make([]byte, 4)
	_, _ = rand.Read(seed)
	for y := 0; y < 30; y++ {
		for x := 0; x < 40; x++ {
			img.Set(x, y, color.RGBA{seed[0] + uint8(x*6), seed[1] + uint8(y*8), seed[2], 255})
		}
	}
	var j bytes.Buffer
	if err := jpeg.Encode(&j, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	raw := j.Bytes()
	tiff := []byte("II*\x00\x08\x00\x00\x00\x00\x00\x00\x00\x00\x00")
	exif := append([]byte("Exif\x00\x00"), tiff...)
	seg := func(marker byte, payload []byte) []byte {
		out := []byte{0xFF, marker, 0, 0}
		binary.BigEndian.PutUint16(out[2:], uint16(len(payload)+2))
		return append(out, payload...)
	}
	out := append([]byte{}, raw[:2]...) // SOI
	out = append(out, seg(0xE1, exif)...)
	out = append(out, seg(0xFE, []byte("booeluo b2dep test comment "+hex.EncodeToString(seed)))...)
	return append(out, raw[2:]...)
}

// The runtime role (moebooru_app) can use the application but cannot change
// the schema.
func TestLiveRuntimeRoleCannotDDL(t *testing.T) {
	l := newLive(t)
	script := `
c = PG.connect(ENV.fetch("MB_DATABASE_URL"))
puts "user=" + c.exec("SELECT current_user").getvalue(0, 0)
puts "posts=" + c.exec("SELECT count(*) FROM posts").getvalue(0, 0)
puts "schema_migrations=" + c.exec("SELECT count(*) FROM schema_migrations").getvalue(0, 0)
# Moebooru's post activation uses a temporary sequence (TEMPORARY privilege).
c.exec("CREATE TEMP SEQUENCE result_id; SELECT nextval('result_id'); DROP SEQUENCE result_id")
puts "temp-sequence=ok"
[
  "CREATE TABLE booeluo_ddl_probe (id int)",
  "CREATE TABLE public.booeluo_ddl_probe (id int)",
  "ALTER TABLE posts ADD COLUMN booeluo_probe int",
  "DROP TABLE tags",
  "TRUNCATE posts",
  "CREATE FUNCTION booeluo_probe() RETURNS int LANGUAGE sql AS 'SELECT 1'",
  "CREATE SCHEMA booeluo_probe",
  "ALTER TABLE posts DISABLE TRIGGER ALL",
  "CREATE INDEX booeluo_probe_idx ON posts (id)",
].each do |sql|
  begin
    c.exec(sql)
    puts "ALLOWED: #{sql}"
  rescue PG::Error => e
    puts "denied #{e.result&.error_field(PG::Result::PG_DIAG_SQLSTATE)}: #{sql}"
  end
end
`
	out, err := exec.Command(l.engine, "exec", "-w", "/app", l.app, "booru-config", "exec", "--", "bundle", "exec", "ruby", "-rpg", "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("probe: %v\n%s", err, out)
	}
	text := string(out)
	t.Log("\n" + text)
	if !strings.Contains(text, "user=moebooru_app") || !strings.Contains(text, "temp-sequence=ok") || !strings.Contains(text, "schema_migrations=185") {
		t.Errorf("runtime role is not moebooru_app")
	}
	if strings.Contains(text, "ALLOWED:") {
		t.Errorf("runtime role ran DDL")
	}
	if strings.Count(text, "denied 42501") != 9 {
		t.Errorf("expected insufficient_privilege (42501) for every statement")
	}
	// Database layout: schema public only, no extension beyond plpgsql,
	// every relation owned by moebooru_owner.
	if s := l.sql("SELECT string_agg(nspname, ',') FROM pg_namespace WHERE nspname NOT LIKE 'pg\\_%' AND nspname <> 'information_schema'"); s != "public" {
		t.Errorf("schemas %q, want public", s)
	}
	if s := l.sql("SELECT string_agg(extname, ',') FROM pg_extension"); s != "plpgsql" {
		t.Errorf("extensions %q", s)
	}
	if s := l.sql("SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = 'public' AND pg_get_userbyid(c.relowner) <> 'moebooru_owner'"); s != "0" {
		t.Errorf("%s relations not owned by moebooru_owner", s)
	}
	if s := l.sql("SELECT rolname || ':' || rolsuper || rolcreatedb || rolcreaterole FROM pg_roles WHERE rolname IN ('moebooru_owner','moebooru_app') ORDER BY 1"); s != "moebooru_app:falsefalsefalse\nmoebooru_owner:falsefalsefalse" {
		t.Errorf("role attributes %q", s)
	}
}

// No Processing container of the project carries a Booru secret, the Booru
// configuration or a BOOELUO_BOORU_*/MB_* variable.
func TestLiveProcessingContainersHaveNoBooru(t *testing.T) {
	l := newLive(t)
	n := 0
	for _, role := range processingRoles {
		name := l.project + "-" + role + "-1"
		out, err := exec.Command(l.engine, "inspect", "--format", "{{json .Config.Env}}|{{json .Mounts}}", name).Output()
		if err != nil {
			continue
		}
		n++
		envJSON, mounts, _ := strings.Cut(string(out), "|")
		var env []string
		_ = json.Unmarshal([]byte(envJSON), &env)
		for _, kv := range env {
			k, _, _ := strings.Cut(kv, "=")
			if strings.HasPrefix(k, "BOOELUO_BOORU") || strings.HasPrefix(k, "MB_") || strings.HasPrefix(k, "BOOELUO_MOEBOORU") {
				t.Errorf("%s has %s", name, k)
			}
		}
		if strings.Contains(mounts, "moebooru") || strings.Contains(mounts, "booru_") {
			t.Errorf("%s mounts Booru files: %s", name, mounts)
		}
		// The secrets visible inside the container.
		if ls, err := exec.Command(l.engine, "inspect", "--format", "{{range .Mounts}}{{.Destination}} {{end}}", name).Output(); err == nil {
			t.Logf("%s mounts: %s", name, strings.TrimSpace(string(ls)))
		}
	}
	if n == 0 {
		t.Skip("no Processing containers in this project")
	}
}
