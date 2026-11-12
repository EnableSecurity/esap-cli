package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestAuthCommandExplainsMissingSettings(t *testing.T) {
	command := authCommand(&config{})
	err := command.Execute()
	if err == nil {
		t.Fatal("accepted missing authentication settings")
	}
	for _, text := range []string{"ESAP_TOKEN", "ESAP_MEMBER", "ESAP_PROJECT", "Authentication setup:"} {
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
				return &http.Response{
					StatusCode: status,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{}`)),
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
			} else if err == nil || !strings.Contains(err.Error(), "Authentication setup:") {
				t.Fatalf("failed check did not show setup instructions: %v", err)
			}
		})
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

func TestMessageRunningDetectsFalsePing(t *testing.T) {
	running, ok := messageRunning([]byte(`{"a":1,"running":false}`))
	if !ok {
		t.Fatal("expected running status to be detected")
	}
	if running {
		t.Fatal("expected running to be false")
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
