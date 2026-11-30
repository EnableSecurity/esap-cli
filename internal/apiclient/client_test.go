package apiclient

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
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

func TestClientRejectsRedirectWithoutFollowing(t *testing.T) {
	loginReached := false
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/login" {
			loginReached = true
			_, _ = response.Write([]byte("login"))
			return
		}
		http.Redirect(response, request, "/login", http.StatusFound)
	}))
	defer server.Close()

	client, err := New(Config{BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Request(context.Background(), http.MethodGet, "/project", nil, "")
	if err == nil {
		t.Fatal("accepted redirect response")
	}
	if response == nil || response.StatusCode != http.StatusFound {
		t.Fatalf("unexpected redirect response: %#v", response)
	}
	if loginReached {
		t.Fatal("followed redirect to login page")
	}
}

func TestClientRejectsRedirectWithoutLocation(t *testing.T) {
	client, err := New(Config{
		BaseURL: "http://example.test",
		HTTPClient: &http.Client{Transport: clientRoundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusFound, Header: make(http.Header), Body: http.NoBody}, nil
		})},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Request(context.Background(), http.MethodGet, "/project", nil, ""); err == nil {
		t.Fatal("accepted redirect without Location")
	}
}

func TestRequestStreamDoesNotBufferResponse(t *testing.T) {
	body := &trackingBody{}
	client, err := New(Config{
		BaseURL: "http://example.test",
		HTTPClient: &http.Client{Transport: clientRoundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: body}, nil
		})},
	})
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.RequestStream(context.Background(), http.MethodGet, "/download", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if body.read {
		t.Fatal("response was read before the caller consumed it")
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

type trackingBody struct {
	read bool
}

func (b *trackingBody) Read([]byte) (int, error) {
	b.read = true
	return 0, io.EOF
}

func (*trackingBody) Close() error {
	return nil
}

type clientRoundTripFunc func(*http.Request) (*http.Response, error)

func (f clientRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}
