package cactus

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Run is one piece of work that a schedule, a queue, a webhook or a person started.
type Run struct {
	ID          string          `json:"id"`
	Project     string          `json:"project"`
	Environment string          `json:"environment"`
	Kind        string          `json:"kind"` // cron, queue, webhook, function or step
	Function    string          `json:"function,omitempty"`
	Queue       string          `json:"queue,omitempty"`
	ScheduledAt *time.Time      `json:"scheduled_at,omitempty"`
	State       string          `json:"state"` // waiting, running, succeeded, failed or canceled
	Input       json.RawMessage `json:"input,omitempty"`
	Result      json.RawMessage `json:"result,omitempty"`
	ErrorCode   string          `json:"error_code,omitempty"`
	Error       string          `json:"error,omitempty"`
	Creator     string          `json:"creator,omitempty"` // the function it acts as
	Parent      string          `json:"parent,omitempty"`  // the Run whose result this one got
	Root        string          `json:"root"`              // the first of the Runs that led to this one
	Depth       int             `json:"depth"`
	Attempts    int             `json:"attempts"`
	DueAt       time.Time       `json:"due_at"`
	Canceling   bool            `json:"canceling,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	StartedAt   *time.Time      `json:"started_at,omitempty"`
	FinishedAt  *time.Time      `json:"finished_at,omitempty"`
	History     []Attempt       `json:"history,omitempty"`  // the newest first; lists do not have it
	Workflow    string          `json:"workflow,omitempty"` // the Run that this one is a step of
	Step        string          `json:"step,omitempty"`     // its name there
	Deadline    *time.Time      `json:"deadline,omitempty"` // of a workflow
	Steps       []Step          `json:"steps,omitempty"`    // of a workflow, in the order they began; lists do not have them
}

// Step is one call or wait of a workflow.
type Step struct {
	Name       string          `json:"name"`
	Kind       string          `json:"kind"`  // call, wait or sleep
	State      string          `json:"state"` // running, succeeded, failed, skipped or canceled
	Function   string          `json:"function,omitempty"`
	Event      string          `json:"event,omitempty"`
	Run        string          `json:"run,omitempty"` // of a call: it has the attempts
	Result     json.RawMessage `json:"result,omitempty"`
	ErrorCode  string          `json:"error_code,omitempty"`
	Error      string          `json:"error,omitempty"`
	Until      *time.Time      `json:"until,omitempty"` // when a wait ends
	StartedAt  time.Time       `json:"started_at"`
	FinishedAt *time.Time      `json:"finished_at,omitempty"`
}

// Attempt is one try at a Run.
type Attempt struct {
	Number     int        `json:"number"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Outcome    string     `json:"outcome,omitempty"`
	Status     int        `json:"status,omitempty"`
	ErrorCode  string     `json:"error_code,omitempty"`
	Error      string     `json:"error,omitempty"`
	Invocation string     `json:"invocation,omitempty"`
}

// RunQuery selects Runs. Empty fields do not filter. Before is the id of a Run.
type RunQuery struct {
	Environment, Function, State, Before string
	Limit                                int
}

func runsPath(project string) string { return "/runs/" + url.PathEscape(project) }

// Runs lists the Runs of a project, the newest first, without their data.
func (c *Client) Runs(ctx context.Context, project string, q RunQuery) ([]Run, error) {
	v := url.Values{}
	for name, value := range map[string]string{"environment": q.Environment, "function": q.Function, "state": q.State, "before": q.Before} {
		if value != "" {
			v.Set(name, value)
		}
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	path := runsPath(project)
	if len(v) > 0 {
		path += "?" + v.Encode()
	}
	return ask[[]Run](ctx, c, http.MethodGet, path, nil)
}

// Run returns one Run with its data and attempts.
func (c *Client) Run(ctx context.Context, project, id string) (Run, error) {
	return ask[Run](ctx, c, http.MethodGet, runsPath(project)+"/"+url.PathEscape(id), nil)
}

type started struct {
	ID string `json:"id"`
}

// StartRun runs a function without waiting for it, after delay, and returns the id
// of the Run. input is a JSON object, or empty.
func (c *Client) StartRun(ctx context.Context, project, environment, function string, input json.RawMessage, delay time.Duration) (string, error) {
	in := map[string]any{"environment": environment, "function": function}
	if len(input) > 0 {
		in["input"] = input
	}
	if delay > 0 {
		in["delay"] = delay.String()
	}
	out, err := ask[started](ctx, c, http.MethodPost, runsPath(project), in)
	return out.ID, err
}

// SendEvent gives an event to a workflow, for the step that waits for it now or later.
// data is any JSON, or empty for null.
func (c *Client) SendEvent(ctx context.Context, project, id, event string, data json.RawMessage) error {
	if len(data) == 0 {
		data = json.RawMessage("null")
	}
	_, err := ask[started](ctx, c, http.MethodPost, runsPath(project)+"/"+url.PathEscape(id)+"/events/"+url.PathEscape(event), data)
	return err
}

// CancelRun ends a Run. One that is running is stopped soon after.
func (c *Client) CancelRun(ctx context.Context, project, id string) error {
	_, err := ask[started](ctx, c, http.MethodPost, runsPath(project)+"/"+url.PathEscape(id)+"/cancel", nil)
	return err
}

// RestartRun begins a Run that is over again, and returns the id of the new one.
func (c *Client) RestartRun(ctx context.Context, project, id string) (string, error) {
	out, err := ask[started](ctx, c, http.MethodPost, runsPath(project)+"/"+url.PathEscape(id)+"/restart", nil)
	return out.ID, err
}
