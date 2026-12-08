// Package net is the HTTP layer the source protocol uses.
//
// The Android app routes every request through OkHttp with a global
// interceptor chain; the desktop app only needs the subset the protocol
// itself relies on — per-site headers, a timeout, GET and form POST, and the
// final URL of a response so relative images can be resolved.
package net

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultTimeout matches Constant.TIMEOUT_SOURCE on Android.
const DefaultTimeout = 15 * time.Second

// maxBody caps a source response so a hostile host cannot exhaust memory.
const maxBody = 16 << 20

// ErrNotHTTP reports a URL whose scheme the client refuses to handle.
var ErrNotHTTP = errors.New("net: not an http(s) url")

// StatusError carries a non-2xx response.
type StatusError struct {
	Code int
	URL  string
	Body string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("net: %s returned %d %s", e.URL, e.Code, http.StatusText(e.Code))
}

// Response is a decoded source response.
type Response struct {
	Body []byte
	// URL is the final URL after redirects. Relative references in the body
	// resolve against it.
	URL *url.URL
}

// Text returns the body as a string.
func (r *Response) Text() string { return string(r.Body) }

// Client performs source requests.
type Client struct {
	HTTP *http.Client
	// Headers are sent on every request before the per-site header.
	Headers map[string]string
	// UserAgent is used when nothing else sets one.
	UserAgent string
}

// New builds a client with the default timeout and a desktop browser UA.
func New() *Client {
	return &Client{
		HTTP: &http.Client{
			Timeout: DefaultTimeout,
			CheckRedirect: func(_ *http.Request, via []*http.Request) error {
				if len(via) >= 10 {
					return errors.New("net: too many redirects")
				}
				return nil
			},
		},
		UserAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36",
	}
}

// WithTimeout returns a shallow copy of c using timeout for its requests.
func (c *Client) WithTimeout(timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	clone := *c
	clone.HTTP = &http.Client{
		Timeout:       timeout,
		Transport:     c.HTTP.Transport,
		CheckRedirect: c.HTTP.CheckRedirect,
		Jar:           c.HTTP.Jar,
	}
	return &clone
}

// Get fetches rawURL.
func (c *Client) Get(ctx context.Context, rawURL string, header map[string]string) (*Response, error) {
	req, err := c.newRequest(ctx, http.MethodGet, rawURL, header, nil)
	if err != nil {
		return nil, err
	}
	return c.do(req)
}

// Call issues a GET with query parameters, or a form POST when post is set.
func (c *Client) Call(ctx context.Context, api string, header map[string]string, params url.Values, post bool) (*Response, error) {
	if !post {
		return c.Get(ctx, withQuery(api, params), header)
	}
	req, err := c.newRequest(ctx, http.MethodPost, api, header, strings.NewReader(params.Encode()))
	if err != nil {
		return nil, err
	}
	return c.do(req)
}

func withQuery(rawURL string, params url.Values) string {
	if len(params) == 0 {
		return rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	for key, values := range params {
		q.Del(key)
		for _, value := range values {
			q.Add(key, value)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func (c *Client) newRequest(ctx context.Context, method, rawURL string, header map[string]string, body io.Reader) (*http.Request, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("%w: %q", ErrNotHTTP, rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	applyHeader(req, c.Headers)
	applyHeader(req, header)
	if req.Header.Get("User-Agent") == "" && c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	return req, nil
}

func (c *Client) do(req *http.Request) (*Response, error) {
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &StatusError{Code: resp.StatusCode, URL: req.URL.String(), Body: preview(data)}
	}
	body := toUTF8(data, charsetOf(resp.Header.Get("Content-Type")))
	final := resp.Request.URL
	if final == nil {
		final = req.URL
	}
	return &Response{Body: body, URL: final}, nil
}

func applyHeader(req *http.Request, header map[string]string) {
	for key, value := range header {
		if key == "" {
			continue
		}
		req.Header.Set(key, value)
	}
}

func preview(data []byte) string {
	text := strings.TrimSpace(string(data))
	if len(text) > 200 {
		text = text[:200] + "…"
	}
	return text
}

// charsetOf extracts the declared charset, defaulting to UTF-8 detection.
func charsetOf(contentType string) string {
	if contentType == "" {
		return ""
	}
	if _, params, err := mime.ParseMediaType(contentType); err == nil {
		return strings.ToLower(params["charset"])
	}
	return ""
}
