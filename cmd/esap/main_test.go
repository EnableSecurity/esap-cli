package main

import (
	"runtime/debug"
	"testing"
)

func TestBuildVersion(t *testing.T) {
	for _, test := range []struct {
		name string
		info *debug.BuildInfo
		want string
	}{
		{"no metadata", nil, "dev"},
		{"module version", &debug.BuildInfo{Main: debug.Module{Version: "v0.0.0-20261112091601-50522d4c841a"}}, "v0.0.0-20261112091601-50522d4c841a"},
		{"checkout", &debug.BuildInfo{Main: debug.Module{Version: "v0.0.0-20261112091601-abc123"}, Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "abc123"}}}, "abc123"},
		{"modified checkout", &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "abc123"}, {Key: "vcs.modified", Value: "true"}}}, "abc123-dirty"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := buildVersion(test.info); got != test.want {
				t.Fatalf("buildVersion() = %q, want %q", got, test.want)
			}
		})
	}
}
