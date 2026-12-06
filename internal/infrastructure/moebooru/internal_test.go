package moebooru

import (
	"net/http"
	"testing"
	"time"

	"github.com/sukanemoero/booeluo/internal/core/config"
)

// Environment proxy variables are ignored; uploads never reuse a pooled
// connection; TLS verification stays on.
func TestTransportSettings(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://proxy.invalid:3128")
	t.Setenv("HTTPS_PROXY", "http://proxy.invalid:3128")
	c, err := New(config.BooruConfig{Enabled: true, Adapter: "moebooru", InstanceID: "x", Endpoint: "https://booru.internal",
		Auth: config.BooruAuthConfig{Username: "u", APIKey: config.NewSecret("k")},
		HTTP: config.BooruHTTPConfig{ConnectTimeout: time.Second, RequestTimeout: time.Second, UploadTimeout: time.Second,
			MaxUploadBytes: 1, MaxOriginalBytes: 1, MaxResponseBytes: 1}})
	if err != nil {
		t.Fatal(err)
	}
	for name, h := range map[string]*http.Client{"api": c.api, "upload": c.upload, "files": c.files} {
		tr := h.Transport.(*http.Transport)
		if tr.Proxy != nil || tr.TLSClientConfig == nil || tr.TLSClientConfig.InsecureSkipVerify || !tr.DisableCompression {
			t.Errorf("%s transport: %+v", name, tr)
		}
		if tr.TLSHandshakeTimeout != time.Second {
			t.Errorf("%s handshake timeout %s", name, tr.TLSHandshakeTimeout)
		}
	}
	if !c.upload.Transport.(*http.Transport).DisableKeepAlives || c.api.Transport.(*http.Transport).DisableKeepAlives {
		t.Error("keep-alive settings")
	}
	if c.api.CheckRedirect == nil || c.upload.CheckRedirect == nil {
		t.Error("redirects not disabled")
	}
}
