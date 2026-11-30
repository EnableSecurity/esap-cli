package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/spf13/cobra"
)

func TestAuthCommandExplainsMissingSettings(t *testing.T) {
	command := authCommand(&config{})
	err := command.Execute()
	if err == nil {
		t.Fatal("accepted missing authentication settings")
	}
	for _, text := range []string{"ESAP_TOKEN", "ESAP_MEMBER", "ESAP_PROJECT", "Authentication setup (Bash/Zsh):", "PowerShell (current session):", "$env:ESAP_TOKEN"} {
		if !strings.Contains(err.Error(), text) {
			t.Fatalf("authentication error does not contain %q: %s", text, err)
		}
	}
}

func TestAuthCommandTriesConfiguredCredentials(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusUnauthorized} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				if request.URL.Path != "/ap/api/member/project" || request.Header.Get("Authorization") != "Bearer token" {
					t.Fatalf("unexpected request: %s %#v", request.URL.Path, request.Header)
				}
				body := `{}`
				if status == http.StatusOK {
					body = `{"id":"project-id","project_name":"Voice"}`
				}
				return &http.Response{
					StatusCode: status,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			})}
			cfg := &config{baseURL: "https://example.test", token: "token", member: "member", project: "project", httpClient: client}
			command := authCommand(cfg)
			var output bytes.Buffer
			command.SetOut(&output)
			err := command.Execute()

			if status == http.StatusOK {
				if err != nil || !strings.Contains(output.String(), "Authentication is valid") {
					t.Fatalf("successful check: output=%q err=%v", output.String(), err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "Authentication setup (Bash/Zsh):") {
				t.Fatalf("failed check did not show setup instructions: %v", err)
			}
		})
	}
}

func TestAuthCommandRejectsUnexpectedProjectResponse(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`<html>login</html>`)),
		}, nil
	})}
	cfg := &config{baseURL: "https://example.test", token: "token", member: "member", project: "project", httpClient: client}
	command := authCommand(cfg)
	if err := command.Execute(); err == nil {
		t.Fatal("accepted a non-project response")
	}
}

func TestProjectPathFromConfigRequiresScope(t *testing.T) {
	if _, err := projectPathFromConfig(&config{}); err == nil {
		t.Fatal("expected missing scope error")
	}
}

func TestProjectPathFromConfigTrimsAndEscapesScope(t *testing.T) {
	got, err := projectPathFromConfig(&config{
		member:  " member one ",
		project: " project/two ",
	})
	if err != nil {
		t.Fatal(err)
	}

	want := "/ap/api/member%20one/project%2Ftwo"
	if got != want {
		t.Fatalf("path mismatch: got %q want %q", got, want)
	}
}

func TestWebsocketURLTrimsAndEscapesScopeOnce(t *testing.T) {
	base, err := url.Parse("https://example.test")
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]struct {
		member  string
		project string
		want    string
	}{
		"spaces":  {"member one", "project two", "wss://example.test/ap/api/member%20one/project%20two/ws?s=token"},
		"padding": {" member ", " project/two ", "wss://example.test/ap/api/member/project%2Ftwo/ws?s=token"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if got := websocketURL(base, test.member, test.project, "token"); got != test.want {
				t.Fatalf("URL mismatch: got %q want %q", got, test.want)
			}
		})
	}
}

func TestMessageRunningDetectsFalsePing(t *testing.T) {
	running, ok := messageRunning([]byte(`{"a":1,"running":false}`))
	if !ok {
		t.Fatal("expected running status to be detected")
	}
	if running {
		t.Fatal("expected running to be false")
	}
}

func TestParamParsersRejectNullJSON(t *testing.T) {
	if _, err := parseStringParams([]string{"target=192.0.2.1"}, "null"); err == nil {
		t.Fatal("module parameters accepted null JSON")
	}
	if _, err := parseAnyParams([]string{"target=192.0.2.1"}, "null"); err == nil {
		t.Fatal("schedule parameters accepted null JSON")
	}
}

func TestCanonicalCommandsUseCanonicalAPIPaths(t *testing.T) {
	tests := []struct {
		name       string
		command    func(*config) *cobra.Command
		args       []string
		wantMethod string
		wantPath   string
	}{
		{"modules list", modulesCommand, []string{"list"}, http.MethodGet, "/ap/api/member/project/modules"},
		{"modules get", modulesCommand, []string{"get", "module-one"}, http.MethodGet, "/ap/api/member/project/modules/module-one"},
		{"modules run", modulesCommand, []string{"run", "module-one", "--param", "target=192.0.2.10"}, http.MethodPost, "/ap/api/member/project/modules/module-one/run"},
		{"runs list", runsCommand, []string{"list", "module-one"}, http.MethodGet, "/ap/api/member/project/modules/module-one/runs"},
		{"runs get", runsCommand, []string{"get", "module-one", "run-one"}, http.MethodGet, "/ap/api/member/project/modules/module-one/runs/run-one"},
		{"runs download", runsCommand, []string{"download", "module-one", "run-one", "results/output.txt"}, http.MethodGet, "/ap/api/member/project/modules/module-one/runs/run-one/download/results/output.txt"},
		{"schedules list", schedulesCommand, []string{"list"}, http.MethodGet, "/ap/api/member/project/schedules"},
		{"schedules add", schedulesCommand, []string{"add", "module-one", "--schedule", "0 * * * *"}, http.MethodPost, "/ap/api/member/project/schedules"},
		{"schedules delete", schedulesCommand, []string{"delete", "schedule-one"}, http.MethodDelete, "/ap/api/member/project/schedules/schedule-one"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := executeCommandRequest(t, test.command, test.args)
			if req.Method != test.wantMethod {
				t.Fatalf("method mismatch: got %q want %q", req.Method, test.wantMethod)
			}
			if req.Path != test.wantPath {
				t.Fatalf("path mismatch: got %q want %q", req.Path, test.wantPath)
			}
		})
	}
}

func TestFailedRunDownloadPreservesExistingFile(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "results.pcap")
	if err := os.WriteFile(destination, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		body := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(errors.New("download failed")))
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(body)}, nil
	})}
	cfg := &config{baseURL: "http://example.test", member: "member", project: "project", httpClient: client}
	command := runDownloadCommand(cfg)
	command.SetArgs([]string{"module-one", "run-one", "results.pcap", "--file", destination})
	if err := command.Execute(); err == nil {
		t.Fatal("download unexpectedly succeeded")
	}
	contents, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != "original" {
		t.Fatalf("existing file was replaced with %q", contents)
	}
}

func TestRunsListUsesRunHistoryPagination(t *testing.T) {
	req := executeCommandRequest(t, runsCommand, []string{
		"list", "module-one",
		"--limit", "25",
		"--cursor", "next/page+cursor",
	})

	if req.Path != "/ap/api/member/project/modules/module-one/runs" {
		t.Fatalf("unexpected path: %s", req.Path)
	}
	if req.Query != "cursor=next%2Fpage%2Bcursor&limit=25" {
		t.Fatalf("unexpected query: %s", req.Query)
	}
}

func TestScheduleUpdateRequest(t *testing.T) {
	req := executeCommandRequest(t, schedulesCommand, []string{
		"update", "schedule-one",
		"--module-id", "module-one",
		"--schedule", "0 * * * *",
		"--param", "target=192.0.2.10",
	})

	if req.Method != http.MethodPut || req.Path != "/ap/api/member/project/schedules/schedule-one" {
		t.Fatalf("unexpected request: %s %s", req.Method, req.Path)
	}
	var body map[string]any
	if err := json.Unmarshal(req.Body, &body); err != nil {
		t.Fatal(err)
	}
	if got := body["moduleid"]; got != "module-one" {
		t.Fatalf("moduleid mismatch: got %#v", got)
	}
	if len(body) != 3 {
		t.Fatalf("unexpected request body: %#v", body)
	}
}

type requestRecord struct {
	Method string
	Path   string
	Query  string
	Body   []byte
}

func executeCommandRequest(t *testing.T, commandFactory func(*config) *cobra.Command, args []string) requestRecord {
	t.Helper()
	var request requestRecord
	httpClient := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var body []byte
		if req.Body != nil {
			body, _ = io.ReadAll(req.Body)
		}
		request = requestRecord{Method: req.Method, Path: req.URL.Path, Query: req.URL.RawQuery, Body: body}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewBufferString(`{}`)),
			Request:    req,
		}, nil
	})}

	cfg := &config{
		baseURL:    "http://example.test",
		member:     "member",
		project:    "project",
		output:     "json",
		httpClient: httpClient,
	}
	command := commandFactory(cfg)
	command.SetArgs(args)
	command.SetOut(&bytes.Buffer{})
	command.SetErr(&bytes.Buffer{})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	return request
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
