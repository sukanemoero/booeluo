package api

import (
	"encoding/json"
	"net/url"
	"testing"
)

func TestWritebackSettingsStrictBody(t *testing.T) {
	for _, raw := range []string{`{}`, `null`, `[]`, `{"enabled":null}`, `{"enabled":"false"}`, `{"enabled":1}`, `{"enabled":true,"enabled":false}`, `{"enabled":true,"other":false}`} {
		var body writebackSettingsBody
		if json.Unmarshal([]byte(raw), &body) == nil {
			t.Fatalf("accepted invalid settings: %s", raw)
		}
	}
	for _, want := range []bool{false, true} {
		b, _ := json.Marshal(map[string]bool{"enabled": want})
		var got writebackSettingsBody
		if err := json.Unmarshal(b, &got); err != nil || got.Enabled != want {
			t.Fatalf("settings %s: %+v %v", b, got, err)
		}
	}
}
func TestWritebackOptOutQuery(t *testing.T) {
	for _, tc := range []struct {
		query        string
		out, invalid bool
	}{{"", false, false}, {"writeback=true", false, false}, {"writeback=false", true, false}, {"writeback=", false, true}, {"writeback=1", false, true}, {"writeback=false&writeback=true", false, true}} {
		q, _ := url.ParseQuery(tc.query)
		got, e := parseWriteback(q)
		if got != tc.out || (e != nil) != tc.invalid {
			t.Fatalf("query %q: %v %v", tc.query, got, e)
		}
	}
}
