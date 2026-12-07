package config

import (
	"strings"
	"testing"
	"time"
)

// withAPI inserts extra (indented two spaces, newline-terminated lines)
// into the api section of validYAML.
func withAPI(extra string) string {
	return strings.Replace(validYAML, "api:\n  principals:", "api:\n"+extra+"  principals:", 1)
}

func TestAPIWebDefaultsOff(t *testing.T) {
	cfg, err := loadRole(t, RoleAPI, validYAML, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := cfg.API
	if a.Session.Enabled || a.Booru.Enabled || a.Booru.EditMode() != BooruEditsOff || a.UI.Dir != "" ||
		len(a.CORS.AllowedOrigins) != 0 || a.Media.ArtifactRoot != "" || len(a.System.NATSMonitors) != 0 {
		t.Fatalf("S7a features must default off: %+v", a)
	}
	if !a.Session.Secure() || a.Session.TTL != 12*time.Hour || a.Session.AdminTTL != time.Hour || a.Session.AllowAdmin ||
		a.Media.MaxBytes != 64<<20 || cfg.NeedsBooruForAPI() {
		t.Fatalf("defaults: %+v", a.Session)
	}
	// Other roles never see the section.
	if w, err := loadRole(t, RoleOutbox, validYAML, nil); err != nil || w.API.Session.TTL != 0 {
		t.Fatalf("outbox api section = %+v, %v", w.API.Session, err)
	}
}

func TestAPIWebEnabled(t *testing.T) {
	y := withAPI(`  listen_address: 127.0.0.1:8080
  session: {enabled: true, allow_admin: true, secure_cookie: false, ttl: 4h, idle_timeout: 1h, admin_ttl: 30m}
  cors: {allowed_origins: ["http://127.0.0.1:5173"]}
  ui: {dir: /srv/ui}
  booru: {enabled: true, edits: unguarded}
  media: {artifact_root: /var/lib/booeluo/artifacts}
  system: {nats_monitors: [{backend: default, url: "http://127.0.0.1:8222"}]}
`) + "writeback:\n  production: false\n"
	cfg, err := loadRole(t, RoleAPI, y, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := cfg.API
	if !a.Session.Enabled || a.Session.Secure() || !a.Session.AllowAdmin || a.Booru.EditMode() != BooruEditsUnguarded ||
		a.UI.Dir != "/srv/ui" || a.System.NATSMonitors[0].Backend != "default" || !cfg.NeedsBooruForAPI() {
		t.Fatalf("api = %+v", a)
	}
}

func TestAPIWebValidation(t *testing.T) {
	for name, tc := range map[string]struct{ api, extra, want string }{
		"insecure cookie public": {api: "  listen_address: 0.0.0.0:8080\n  session: {enabled: true, secure_cookie: false}\n",
			want: "secure_cookie false"},
		"admin ttl above ttl": {api: "  session: {enabled: true, ttl: 1h, admin_ttl: 2h}\n", want: "admin_ttl"},
		"origin with path":    {api: "  cors: {allowed_origins: [\"http://a.example/x\"]}\n", want: "allowed_origins[0]"},
		"origin upper":        {api: "  cors: {allowed_origins: [\"http://A.example\"]}\n", want: "lower case"},
		"origin scheme":       {api: "  cors: {allowed_origins: [\"ftp://a.example\"]}\n", want: "allowed_origins[0]"},
		"relative ui":         {api: "  ui: {dir: ui/dist}\n", want: "api.ui.dir"},
		"unguarded prod":      {api: "  booru: {enabled: true, edits: unguarded}\n", want: "writeback.production"},
		"edits no bff":        {api: "  booru: {edits: guarded}\n", want: "requires api.booru.enabled"},
		"edits unknown":       {api: "  booru: {enabled: true, edits: yes}\n", want: "off, guarded or unguarded"},
		"public monitor":      {api: "  system: {nats_monitors: [{backend: default, url: \"http://8.8.8.8:8222\"}]}\n", want: "loopback or private"},
		"monitor creds":       {api: "  system: {nats_monitors: [{backend: default, url: \"http://u:p@127.0.0.1:8222\"}]}\n", want: "credentials"},
		"monitor dup": {api: "  system: {nats_monitors: [{backend: a, url: \"http://127.0.0.1:1\"}, {backend: a, url: \"http://127.0.0.1:2\"}]}\n",
			want: "unique backend"},
		"media bounds": {api: "  media: {max_bytes: 10}\n", want: "api.media.max_bytes"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := loadRole(t, RoleAPI, withAPI(tc.api)+tc.extra, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
