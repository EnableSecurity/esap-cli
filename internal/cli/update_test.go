package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"runtime/debug"
	"strings"
	"testing"
)

const testHash = "2400d99f4bb8e15adeb23591a70a2e96b7d1b0f9"
const testVersion = "v0.0.0-20261112103429-2400d99f4bb8"
const testResponse = `{"sha":"2400d99f4bb8e15adeb23591a70a2e96b7d1b0f9","commit":{"committer":{"date":"2026-11-12T10:34:29Z"}}}`

func TestInstalledRevision(t *testing.T) {
	for _, test := range []struct {
		name, version, ref, timestamp string
		info                          *debug.BuildInfo
	}{
		{"module", testVersion, testHash[:12], "2026-11-12T10:34:29Z", nil},
		{"prerelease", "v1.10.3-0.20261112103429-2400d99f4bb8", testHash[:12], "2026-11-12T10:34:29Z", nil},
		{"checkout", testHash, testHash, "2026-11-12T10:34:29Z", &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: testHash}, {Key: "vcs.time", Value: "2026-11-12T10:34:29Z"}}}},
		{"unknown", "dev", "", "", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := installedRevision(test.version, test.info)
			if got.Version != test.version || got.Ref != test.ref || got.Timestamp != test.timestamp {
				t.Fatalf("installedRevision() = %+v", got)
			}
		})
	}
}

func TestUpdateCheck(t *testing.T) {
	for _, test := range []struct {
		name, installed string
		available       bool
	}{
		{"current module", testVersion, false},
		{"older module", "v0.0.0-20261111103429-111111111111", true},
		{"same ref different time", "v0.0.0-20261111103429-2400d99f4bb8", true},
		{"same time different ref", "v0.0.0-20261112103429-111111111111", true},
		{"current checkout", testHash, false},
		{"dirty checkout", testHash + "-dirty", true},
		{"unknown build", "dev", true},
		{"tag without ref", "v1.2.3", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				if request.URL.String() != latestCommitURL || request.Header.Get("Authorization") != "" || request.Header.Get("User-Agent") != "esap-cli" {
					t.Fatalf("unexpected module request: %s %#v", request.URL, request.Header)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(testResponse)), Header: make(http.Header)}, nil
			})}
			info := (*debug.BuildInfo)(nil)
			if strings.HasPrefix(test.name, "current checkout") || strings.HasPrefix(test.name, "dirty checkout") {
				info = &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: testHash}, {Key: "vcs.time", Value: "2026-11-12T10:34:29Z"}}}
			}
			cmd := updateCommand(&config{httpClient: client, output: "json"}, installedRevision(test.installed, info))
			cmd.SetArgs([]string{"check"})
			var output bytes.Buffer
			cmd.SetOut(&output)
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			var result struct {
				Installed       revision `json:"installed"`
				Latest          revision `json:"latest"`
				UpdateAvailable bool     `json:"update_available"`
			}
			if err := json.Unmarshal(output.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.UpdateAvailable != test.available || result.Latest.Ref != testHash || result.Latest.Timestamp != "2026-11-12T10:34:29Z" {
				t.Fatalf("unexpected update check: %+v", result)
			}
		})
	}
}

func TestUpdateCheckPretty(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(testResponse)), Header: make(http.Header)}, nil
	})}
	cmd := updateCommand(&config{httpClient: client, output: "pretty"}, revision{Version: "dev"})
	cmd.SetArgs([]string{"check"})
	var output bytes.Buffer
	cmd.SetOut(&output)
	if err := cmd.Execute(); err != nil || !strings.Contains(output.String(), "Installed: dev (unknown, unknown)") || !strings.Contains(output.String(), "Update available: true") {
		t.Fatalf("unexpected update check output=%q err=%v", output.String(), err)
	}
}

func TestUpdateCheckUnavailable(t *testing.T) {
	for _, test := range []struct {
		name, body string
		status     int
	}{
		{"private", "not found", http.StatusNotFound},
		{"malformed", `{`, http.StatusOK},
		{"missing timestamp", strings.Replace(testResponse, "2026-11-12T10:34:29Z", "", 1), http.StatusOK},
		{"missing ref", strings.Replace(testResponse, testHash, "", 1), http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: test.status, Body: io.NopCloser(strings.NewReader(test.body)), Header: make(http.Header)}, nil
			})}
			cmd := updateCommand(&config{httpClient: client, output: "json"}, revision{Version: testVersion})
			cmd.SilenceUsage, cmd.SilenceErrors = true, true
			cmd.SetArgs([]string{"check"})
			var output bytes.Buffer
			cmd.SetOut(&output)
			if err := cmd.Execute(); err == nil || output.Len() != 0 {
				t.Fatalf("expected unavailable result without JSON, got output=%q err=%v", output.String(), err)
			}
		})
	}
}
