package moebooru_test

// Live tests against a real Moebooru (the pinned revision). They are
// skipped unless BOOELUO_TEST_MOEBOORU_URL, BOOELUO_TEST_MOEBOORU_USER and
// BOOELUO_TEST_MOEBOORU_API_KEY (or BOOELUO_TEST_MOEBOORU_API_KEY_FILE)
// are set. The account needs level >= 30 (Privileged) so uploads become
// active. They upload synthetic images only, with tags prefixed
// booeluo_live_<random>; point them at a disposable instance.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sukanemoero/booeluo/internal/core/booru"
	"github.com/sukanemoero/booeluo/internal/core/config"
	"github.com/sukanemoero/booeluo/internal/infrastructure/moebooru"
	"github.com/sukanemoero/booeluo/internal/infrastructure/moebooru/clienttest"
)

func liveConfig(t *testing.T) config.BooruConfig {
	t.Helper()
	endpoint, user := os.Getenv("BOOELUO_TEST_MOEBOORU_URL"), os.Getenv("BOOELUO_TEST_MOEBOORU_USER")
	key := os.Getenv("BOOELUO_TEST_MOEBOORU_API_KEY")
	if f := os.Getenv("BOOELUO_TEST_MOEBOORU_API_KEY_FILE"); f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read BOOELUO_TEST_MOEBOORU_API_KEY_FILE: %v", err)
		}
		key = strings.TrimSpace(string(b))
	}
	if endpoint == "" || user == "" || key == "" {
		t.Skip("set BOOELUO_TEST_MOEBOORU_URL, BOOELUO_TEST_MOEBOORU_USER and BOOELUO_TEST_MOEBOORU_API_KEY(_FILE)")
	}
	return config.BooruConfig{
		Enabled: true, Adapter: config.BooruAdapterMoebooru, InstanceID: "live-test", Endpoint: endpoint,
		Auth: config.BooruAuthConfig{Username: user, APIKey: config.NewSecret(key)},
		HTTP: config.BooruHTTPConfig{ConnectTimeout: 5 * time.Second, RequestTimeout: 30 * time.Second, UploadTimeout: 2 * time.Minute,
			MaxUploadBytes: 64 << 20, MaxOriginalBytes: 64 << 20, MaxResponseBytes: 4 << 20},
	}
}

func liveClient(t *testing.T, cfg config.BooruConfig) *moebooru.Client {
	t.Helper()
	c, err := moebooru.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

// liveExpect asserts the class and that the key never appears.
func liveExpect(t *testing.T, err, class error, key string) {
	t.Helper()
	if !errors.Is(err, class) {
		t.Fatalf("err = %v, want %v", err, class)
	}
	if strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "api_key") {
		t.Fatal("error leaks credentials")
	}
}

// jpegWithComment returns a synthetic JPEG carrying a COM segment, which
// upstream strips (jhead -dc) before computing the stored MD5.
func jpegWithComment(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 24))
	if _, err := rand.Read(img.Pix); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	comment := []byte("booeluo live test comment segment")
	seg := []byte{0xff, 0xfe, byte((len(comment) + 2) >> 8), byte(len(comment) + 2)}
	out := append([]byte{}, b[:2]...)
	out = append(out, seg...)
	out = append(out, comment...)
	return append(out, b[2:]...)
}

func TestLive(t *testing.T) {
	cfg := liveConfig(t)
	key := cfg.Auth.APIKey.Reveal()
	c := liveClient(t, cfg)
	ctx := context.Background()
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	prefix := "booeluo_live_" + hex.EncodeToString(rnd[:]) + "_"

	clienttest.Run(t, clienttest.Harness{Client: c, MaxUploadBytes: cfg.HTTP.MaxUploadBytes, TagPrefix: prefix, FindAttempts: 20})

	t.Run("jpeg_metadata_stripped", func(t *testing.T) {
		data := jpegWithComment(t)
		sub := clienttest.MD5(data)
		res, err := c.Upload(ctx, clienttest.Request(data, "exif.jpg", prefix+"jpeg"))
		if err != nil || res.Duplicate {
			t.Fatalf("%+v %v", res, err)
		}
		posts, err := c.GetPosts(ctx, []int64{res.PostID})
		if err != nil || len(posts) != 1 {
			t.Fatalf("%+v %v", posts, err)
		}
		p := posts[0]
		if p.MD5 == sub || p.FileSize >= int64(len(data)) {
			t.Fatalf("stored md5/size not transformed: %+v", p)
		}
		if f, err := c.FindByMD5(ctx, sub); err != nil || len(f) != 0 {
			t.Fatalf("found by submitted md5: %+v %v", f, err)
		}
		if f := clienttest.Find(t, c, p.MD5, 5); len(f) != 1 || f[0].ID != p.ID {
			t.Fatalf("not found by stored md5: %+v", f)
		}
		rc, err := c.OpenOriginal(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil || clienttest.MD5(b) != p.MD5 || int64(len(b)) != p.FileSize {
			t.Fatalf("served %d bytes md5 %s, reported %s / %d (%v)", len(b), clienttest.MD5(b), p.MD5, p.FileSize, err)
		}
		// The same submitted bytes again: duplicate of the stored post.
		res2, err := c.Upload(ctx, clienttest.Request(data, "exif.jpg"))
		if err != nil || !res2.Duplicate || res2.PostID != p.ID {
			t.Fatalf("re-upload = %+v %v", res2, err)
		}
	})

	t.Run("source_url_with_file_is_not_fetched", func(t *testing.T) {
		data := clienttest.PNG(t, 8, 8)
		req := clienttest.Request(data, "s.png")
		req.Source = "http://192.0.2.1/never-fetched.png"
		start := time.Now()
		res, err := c.Upload(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		posts, err := c.GetPosts(ctx, []int64{res.PostID})
		if err != nil || len(posts) != 1 || posts[0].Source != req.Source || posts[0].MD5 != clienttest.MD5(data) {
			t.Fatalf("%+v %v", posts, err)
		}
		if d := time.Since(start); d > 10*time.Second {
			t.Fatalf("upload took %s: source fetched?", d)
		}
	})

	t.Run("unauthorized", func(t *testing.T) {
		for name, mutate := range map[string]func(*config.BooruConfig){
			"bad key":      func(c *config.BooruConfig) { c.Auth.APIKey = config.NewSecret("x" + key) },
			"unknown user": func(c *config.BooruConfig) { c.Auth.Username = "booeluo_no_such_user_" + hex.EncodeToString(rnd[:]) },
		} {
			bad := cfg
			mutate(&bad)
			bc := liveClient(t, bad)
			liveExpect(t, bc.Probe(ctx), booru.ErrUnauthorized, key)
			_, err := bc.FindByMD5(ctx, strings.Repeat("0", 32))
			liveExpect(t, err, booru.ErrUnauthorized, key)
			data := clienttest.PNG(t, 8, 8)
			_, err = bc.Upload(ctx, clienttest.Request(data, "u.png", prefix+"unauth"))
			liveExpect(t, err, booru.ErrUnauthorized, key)
			if p, err := c.FindByMD5(ctx, clienttest.MD5(data)); err != nil || len(p) != 0 {
				t.Fatalf("%s: rejected upload created a post: %+v %v", name, p, err)
			}
		}
	})

	t.Run("timeout_after_body_sent_is_uncertain", func(t *testing.T) {
		if testing.Short() {
			t.Skip("short")
		}
		data := clienttest.PNG(t, 1600, 1600)
		short := cfg
		short.HTTP.UploadTimeout = 250 * time.Millisecond
		sc := liveClient(t, short)
		_, err := sc.Upload(ctx, clienttest.Request(data, "big.png", prefix+"timeout"))
		liveExpect(t, err, booru.ErrUncertain, key)
		// Upstream keeps processing: the post appears later.
		if p := clienttest.Find(t, c, clienttest.MD5(data), 60); len(p) != 1 {
			t.Fatal("post of the uncertain upload never appeared")
		} else {
			t.Logf("uncertain upload became post %d", p[0].ID)
		}
	})
}
