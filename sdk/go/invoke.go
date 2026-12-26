package cactus

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Reply is the answer of a function.
type Reply struct {
	Status       int
	InvocationID string
	Xray         bool // a debug call whose X-ray can be read
}

// Invoke calls a function through the gateway. alias may be "prod", a tag, or
// "preview/<owner>/<name>/<pr>". The body goes to out as it arrives: a stream
// lasts for as long as the function allows.
func (c *Client) Invoke(ctx context.Context, project, alias, method, path string, payload []byte, debug bool, out io.Writer) (Reply, error) {
	return c.reply(ctx, method, "/run/"+url.PathEscape(project)+"/"+strings.Trim(alias, "/")+"/"+strings.TrimLeft(path, "/"), payload, debug, out)
}

// InvokeByName calls a function whatever its routes are, with payload as its
// input. The rest is as for Invoke.
func (c *Client) InvokeByName(ctx context.Context, project, alias, function string, payload []byte, debug bool, out io.Writer) (Reply, error) {
	return c.reply(ctx, http.MethodPost, "/call/"+url.PathEscape(project)+"/"+strings.Trim(alias, "/")+"/"+url.PathEscape(function), payload, debug, out)
}

func (c *Client) reply(ctx context.Context, method, path string, payload []byte, debug bool, out io.Writer) (Reply, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.url(path), bytes.NewReader(payload))
	if err != nil {
		return Reply{}, err
	}
	if len(payload) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	if debug {
		req.Header.Set("X-Cactus-Debug", "1")
	}
	resp, err := c.do(c.patient(), req)
	if err != nil {
		return Reply{}, err
	}
	defer resp.Body.Close()
	r := Reply{Status: resp.StatusCode, InvocationID: resp.Header.Get("X-Cactus-Invocation-Id"), Xray: resp.Header.Get("X-Cactus-Xray") != ""}
	if _, err := io.Copy(out, resp.Body); err != nil {
		return r, fmt.Errorf("the reply is not complete: %w", err)
	}
	return r, nil
}
