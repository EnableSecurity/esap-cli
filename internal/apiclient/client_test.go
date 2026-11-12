package apiclient

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"
)

func TestClientUsesBearerToken(t *testing.T) {
	client, err := New(Config{
		BaseURL: "http://example.test",
		Token:   "secret-token",
	})
	if err != nil {
		t.Fatal(err)
	}

	req, err := client.NewRequest(context.Background(), http.MethodGet, "/ap/api/projects", nil)
	if err != nil {
		t.Fatal(err)
	}

	got := req.Header.Get("Authorization")
	want := "Bearer secret-token"
	if got != want {
		t.Fatalf("authorization mismatch: got %q want %q", got, want)
	}
}

func TestDefaultBaseURLUsesPublicUIEndpoint(t *testing.T) {
	client, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}

	const want = "https://www.attackplatform.io"
	if got := client.BaseURL().String(); got != want {
		t.Fatalf("default base URL mismatch: got %q want %q", got, want)
	}
}

func TestDoLimitRejectsOversizedResponse(t *testing.T) {
	client, err := New(Config{
		BaseURL: "http://example.test",
		HTTPClient: &http.Client{Transport: clientRoundTripFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewBufferString("12345"))}, nil
		})},
	})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := client.NewRequest(context.Background(), http.MethodGet, "/download", nil)
	if _, err := client.DoLimit(req, 4); err == nil {
		t.Fatal("accepted oversized response")
	}
}

func TestEmptyTokenDoesNotAuthenticate(t *testing.T) {
	client, err := New(Config{BaseURL: "http://example.test"})
	if err != nil {
		t.Fatal(err)
	}

	req, err := client.NewRequest(context.Background(), http.MethodGet, "/ap/api/projects", nil)
	if err != nil {
		t.Fatal(err)
	}

	if got := req.Header.Get("Authorization"); got != "" {
		t.Fatalf("unexpected authorization header: %q", got)
	}
}

type clientRoundTripFunc func(*http.Request) (*http.Response, error)

func (f clientRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}
