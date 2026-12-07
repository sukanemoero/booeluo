package dotenv

import (
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name, in string
		want     map[string]string
		bad      bool
	}{
		{"empty", "", map[string]string{}, false},
		{"basic", "A=x\nB=\n", map[string]string{"A": "x", "B": ""}, false},
		{"export", " export A_1 = test \n", map[string]string{"A_1": "test"}, false},
		{"crlf", "A=hello\r\nB=world\r\n", map[string]string{"A": "hello", "B": "world"}, false},
		{"bom", "\xef\xbb\xbfA=x", map[string]string{"A": "x"}, false},
		{"comments", "# heading\nA=abc # comment\nB=abc#def\n", map[string]string{"A": "abc", "B": "abc#def"}, false},
		{"empty_comment", "A=# comment", map[string]string{"A": ""}, false},
		{"single", "A='literal $HOME # x'", map[string]string{"A": "literal $HOME # x"}, false},
		{"double", `A="quoted \"x\" $HOME # ok" # note`, map[string]string{"A": `quoted "x" $HOME # ok`}, false},
		{"commands_are_data", "A=$(touch /DO_NOT_EXECUTE)\nB=`whoami`", map[string]string{"A": "$(touch /DO_NOT_EXECUTE)", "B": "`whoami`"}, false},
		{"no_expansion", "A=${B}\nB=hello", map[string]string{"A": "${B}", "B": "hello"}, false},
		{"quoted_backslash", `A='C:\path\file'`, map[string]string{"A": `C:\path\file`}, false},
		{"duplicate", "A=x\nA=y", nil, true},
		{"missing_equals", "PRIVATE_CANARY", nil, true},
		{"bad_key", "1A=PRIVATE_CANARY", nil, true},
		{"spaces_key", "A B=PRIVATE_CANARY", nil, true},
		{"unfinished_single", "A='PRIVATE_CANARY", nil, true},
		{"unfinished_double", "A=\"PRIVATE_CANARY", nil, true},
		{"tail", "A='PRIVATE_CANARY' garbage", nil, true},
		{"multiline", "A='a\nb'", nil, true},
		{"escaped_newline", `A="a\nb"`, nil, true},
		{"nul", "A=a\x00b", nil, true},
		{"invalid_utf8", "A=\xff", nil, true},
		{"unknown_escape", `A="PRIVATE_CANARY\q"`, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(strings.NewReader(tt.in))
			if (err != nil) != tt.bad {
				t.Fatalf("error status mismatch: %v", err)
			}
			if err != nil && strings.Contains(err.Error(), "PRIVATE_CANARY") {
				t.Fatal("input value leaked in error")
			}
			if !tt.bad && !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}

type failedReader struct{}

func (failedReader) Read([]byte) (int, error) { return 0, errors.New("PRIVATE_CANARY") }

func TestBoundsAndReadErrors(t *testing.T) {
	for _, r := range []io.Reader{nil, strings.NewReader(strings.Repeat("x", MaxBytes+1)), failedReader{}} {
		_, err := Parse(r)
		if err == nil || strings.Contains(err.Error(), "PRIVATE_CANARY") {
			t.Fatal("expected bounded, redacted failure")
		}
	}
}

func TestOverlay(t *testing.T) {
	env := map[string]string{"A": "dotenv", "B": "dotenv", "EMPTY": "fallback"}
	process := func(k string) (string, bool) {
		if k == "A" {
			return "process", true
		}
		if k == "EMPTY" {
			return "", true
		}
		return "", false
	}
	lookup := Overlay(process, env)
	env["B"] = "mutated"
	if v, _ := lookup("A"); v != "process" {
		t.Fatal("wrong precedence")
	}
	if v, _ := lookup("B"); v != "dotenv" {
		t.Fatal("input map was not copied")
	}
	if v, ok := lookup("EMPTY"); !ok || v != "" {
		t.Fatal("explicit empty must win")
	}
	if _, ok := lookup("MISSING"); ok {
		t.Fatal("missing became present")
	}
	if v, _ := Overlay(nil, map[string]string{"A": "x"})("A"); v != "x" {
		t.Fatal("nil process")
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				lookup("A")
			}
		}()
	}
	wg.Wait()
}

func FuzzParseNeverPanics(f *testing.F) {
	for _, v := range []string{"A=x", "A='x'", "A=\"x\"", "A=$(false)", "\x00"} {
		f.Add(v)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) < MaxBytes+2 {
			_, _ = Parse(strings.NewReader(s))
		}
	})
}
