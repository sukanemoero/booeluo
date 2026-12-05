package main

import "testing"

func TestRunFlags(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want int
	}{
		"help":           {[]string{"-h"}, 0},
		"long help":      {[]string{"-help"}, 0},
		"unknown flag":   {[]string{"-nope"}, 2},
		"no config":      {[]string{"-config", ""}, 2},
		"extra argument": {[]string{"-config", "x.yaml", "extra"}, 2},
		"bad timeout":    {[]string{"-config", "x.yaml", "-lock-timeout", "0s"}, 2},
		"seed verify":    {[]string{"-config", "x.yaml", "-verify", "-seed-profiles"}, 2},
		"fixture verify": {[]string{"-config", "x.yaml", "-verify", "-fixture-root", "d", "-register-fixture", "a.png"}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("BOOELUO_CONFIG", "")
			if got := run(tc.args); got != tc.want {
				t.Errorf("run(%q) = %d, want %d", tc.args, got, tc.want)
			}
		})
	}
}
