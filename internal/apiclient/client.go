package apiclient

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const userAgent = "esap"

const DefaultBaseURL = "https://www.attackplatform.io"

type Config struct {
	BaseURL    string
	Token      string
	Timeout    time.Duration
	HTTPClient *http.Client
}

type Client struct {
	baseURL *url.URL
	cfg     Config
	http    *http.Client
}

type Response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

type APIError struct {
	StatusCode int
	Body       string
}

func (e *APIError) Error() string {
	body := strings.TrimSpace(e.Body)
	if body == "" {
		return fmt.Sprintf("api request failed with status %d", e.StatusCode)
	}
	return fmt.Sprintf("api request failed with status %d: %s", e.StatusCode, body)
}

func New(cfg Config) (*Client, error) {
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 30 * time.Second
	}

	baseURL, err := url.Parse(cfg.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse base URL: %w", err)
	}
	if baseURL.Scheme == "" || baseURL.Host == "" {
		return nil, fmt.Errorf("base URL must include scheme and host")
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: cfg.Timeout}
	} else {
		copy := *httpClient
		httpClient = &copy
	}
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	return &Client{
		baseURL: baseURL,
		cfg:     cfg,
		http:    httpClient,
	}, nil
}

func (c *Client) BaseURL() *url.URL {
	copy := *c.baseURL
	return &copy
}

func (c *Client) NewRequest(ctx context.Context, method, requestPath string, body io.Reader) (*http.Request, error) {
	endpoint, err := c.resolveURL(requestPath)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	c.applyAuth(req)

	return req, nil
}

func (c *Client) Do(req *http.Request) (*Response, error) {
	return c.DoLimit(req, 0)
}

// DoLimit executes a request and rejects response bodies larger than maxBytes.
// A non-positive limit preserves the default unbounded behavior.
func (c *Client) DoLimit(req *http.Request, maxBytes int64) (*Response, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	reader := io.Reader(resp.Body)
	if maxBytes > 0 {
		reader = io.LimitReader(resp.Body, maxBytes+1)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	if maxBytes > 0 && int64(len(body)) > maxBytes {
		return nil, fmt.Errorf("response body exceeds %d bytes", maxBytes)
	}

	result := &Response{
		StatusCode: resp.StatusCode,
		Header:     resp.Header.Clone(),
		Body:       body,
	}
	if resp.StatusCode >= http.StatusMultipleChoices {
		return result, &APIError{StatusCode: resp.StatusCode, Body: string(body)}
	}
	return result, nil
}

func (c *Client) Request(ctx context.Context, method, path string, body io.Reader, contentType string) (*Response, error) {
	req, err := c.NewRequest(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return c.Do(req)
}

func (c *Client) RequestStream(ctx context.Context, method, path string, body io.Reader, contentType string) (*http.Response, error) {
	req, err := c.NewRequest(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < http.StatusMultipleChoices {
		return resp, nil
	}
	defer resp.Body.Close()
	responseBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if readErr != nil {
		return resp, readErr
	}
	return resp, &APIError{StatusCode: resp.StatusCode, Body: string(responseBody)}
}

func (c *Client) resolveURL(requestPath string) (string, error) {
	if requestPath == "" {
		return "", fmt.Errorf("request path is required")
	}
	if absolute, err := url.Parse(requestPath); err == nil && absolute.Scheme != "" && absolute.Host != "" {
		return absolute.String(), nil
	}

	rel, err := url.Parse(requestPath)
	if err != nil {
		return "", fmt.Errorf("parse request path: %w", err)
	}
	base := *c.baseURL
	return base.ResolveReference(rel).String(), nil
}

func (c *Client) applyAuth(req *http.Request) {
	if c.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	}
}
