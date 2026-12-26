package cactus

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// LogLine is one line of function output.
type LogLine struct {
	Seq         uint64    `json:"seq"`
	Time        time.Time `json:"time"`
	Project     string    `json:"project"`
	Environment string    `json:"environment"`
	Function    string    `json:"function"`
	Version     string    `json:"version"`
	Invocation  string    `json:"invocation"`
	Level       string    `json:"level,omitempty"`
	Message     string    `json:"message"`
}

// LogFilter selects log lines.
type LogFilter struct {
	Project, Environment, Function, Invocation, Contains, Level string
	Backlog                                                     int
}

func (f LogFilter) query() string {
	q := url.Values{}
	for k, v := range map[string]string{"project": f.Project, "environment": f.Environment, "level": f.Level, "function": f.Function, "invocation": f.Invocation, "contains": f.Contains} {
		if v != "" {
			q.Set(k, v)
		}
	}
	q.Set("backlog", strconv.Itoa(f.Backlog))
	return q.Encode()
}

// Logs streams log lines to emit. With follow it keeps going and reconnects,
// resuming after the last line it saw; without it, it returns once the backlog
// has been delivered and the stream is quiet for idle.
func (c *Client) Logs(ctx context.Context, f LogFilter, follow bool, idle time.Duration, emit func(LogLine)) error {
	var last uint64
	backoff := 500 * time.Millisecond
	for {
		err := c.stream(ctx, f, last, follow, idle, func(l LogLine) {
			last = l.Seq
			emit(l)
		})
		if !follow {
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
		var api *APIError
		if errors.As(err, &api) && api.Status/100 == 4 {
			return err // a bad request will not get better
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		if backoff < 8*time.Second {
			backoff *= 2
		}
		f.Backlog = 0 // the resume point replaces the backlog
	}
}

func (c *Client) stream(ctx context.Context, f LogFilter, after uint64, follow bool, idle time.Duration, emit func(LogLine)) error {
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(sctx, http.MethodGet, c.url("/api/v1/logs?"+f.query()), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	if after > 0 {
		req.Header.Set("Last-Event-ID", strconv.FormatUint(after, 10))
	}
	resp, err := c.do(c.patient(), req) // a stream has no overall deadline
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		return failure(resp.StatusCode, b)
	}

	lines := make(chan string)
	scanErr := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			select {
			case lines <- sc.Text():
			case <-sctx.Done():
				return
			}
		}
		scanErr <- sc.Err()
		close(lines)
	}()

	var timer <-chan time.Time
	if !follow {
		timer = time.After(idle)
	}
	for {
		select {
		case ln, ok := <-lines:
			if !ok {
				if err := <-scanErr; err != nil && !errors.Is(err, context.Canceled) {
					return err
				}
				return io.EOF // the server closed the stream
			}
			if !strings.HasPrefix(ln, "data: ") {
				continue
			}
			var l LogLine
			if json.Unmarshal([]byte(strings.TrimPrefix(ln, "data: ")), &l) == nil {
				emit(l)
				if !follow {
					timer = time.After(idle)
				}
			}
		case <-timer:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

// Lines lists past log lines, oldest first.
func (c *Client) Lines(ctx context.Context, p Past) ([]LogLine, error) {
	return ask[[]LogLine](ctx, c, http.MethodGet, "/logs/lines"+p.query(), nil)
}
