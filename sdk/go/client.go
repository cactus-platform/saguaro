// Package cactus is the Go SDK of the Cactus API. The CLI and the TUI are built
// on it.
package cactus

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client calls the API at BaseURL.
type Client struct {
	BaseURL string
	HTTP    *http.Client
	Token   string // sent as a bearer token when set
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 5 * time.Minute}
}

// patient is the HTTP client for replies that last as long as they need.
func (c *Client) patient() *http.Client {
	hc := *c.http()
	hc.Timeout = 0
	return &hc
}

func (c *Client) do(hc *http.Client, req *http.Request) (*http.Response, error) {
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	return hc.Do(req)
}

func (c *Client) url(path string) string { return strings.TrimRight(c.BaseURL, "/") + path }

// APIError is an error answered by the API.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("%s (%d): %s", e.Code, e.Status, e.Message)
	}
	return fmt.Sprintf("api answered %d", e.Status)
}

// NoRoute reports whether the API does not know what was asked for at all, unlike
// a project that it does not have. It is older than this SDK then.
func (e *APIError) NoRoute() bool {
	return e.Code == "" && (e.Status == http.StatusNotFound || e.Status == http.StatusMethodNotAllowed)
}

type envelope struct {
	Data  json.RawMessage `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// failure reads the error that the API answered.
func failure(status int, body []byte) error {
	var env envelope
	_ = json.Unmarshal(body, &env) // a proxy may answer something else
	e := &APIError{Status: status}
	if env.Error != nil {
		e.Code, e.Message = env.Error.Code, env.Error.Message
	}
	return e
}

// call performs req and decodes the envelope's data into out.
func (c *Client) call(req *http.Request, out any) error {
	resp, err := c.do(c.http(), req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return failure(resp.StatusCode, body)
	}
	if len(body) > maxReply {
		return fmt.Errorf("the answer of %s is too large", req.URL.Path)
	}
	if out == nil || len(body) == 0 {
		return nil
	}
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		return fmt.Errorf("%s does not answer like the Cactus API: %w", c.BaseURL, err)
	}
	if len(env.Data) > 0 {
		return json.Unmarshal(env.Data, out)
	}
	return nil
}

const maxReply = 8 << 20

// Do calls path, below /api/v1, with in as JSON and reads the data of the answer
// into out. Both can be nil. It is for what has no method of its own here.
func (c *Client) Do(ctx context.Context, method, path string, in, out any) error {
	var body bytes.Buffer
	if in != nil {
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url("/api/v1"+path), &body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.call(req, out)
}

// ask is Do for one kind of answer.
func ask[T any](ctx context.Context, c *Client, method, path string, in any) (T, error) {
	var out T
	err := c.Do(ctx, method, path, in, &out)
	return out, err
}
