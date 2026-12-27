package cactus

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Deployment is one attempt to change what an environment, a tag or a preview
// serves.
type Deployment struct {
	ID          string     `json:"id"`
	Number      int        `json:"number"`      // counts in each project
	Environment string     `json:"environment"` // empty when it failed before that was known
	Kind        string     `json:"kind"`        // env, tag or preview
	Source      string     `json:"source"`      // upload, git, rollback or promotion
	Ref         string     `json:"ref,omitempty"`
	Commit      string     `json:"commit,omitempty"` // for an upload, what the client said
	Dirty       bool       `json:"dirty,omitempty"`
	From        string     `json:"from,omitempty"` // the deployment that a rollback or a promotion serves again
	Status      string     `json:"status"`         // building, ready, failed or interrupted
	Reason      string     `json:"reason,omitempty"`
	Release     string     `json:"release,omitempty"` // the same one is the same code
	Changed     []string   `json:"changed,omitempty"` // functions that differ from what was served before
	Unchanged   []string   `json:"unchanged,omitempty"`
	By          string     `json:"by,omitempty"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
}

// DeploymentDetail is a deployment with what its build said.
type DeploymentDetail struct {
	Deployment
	Diagnostics []string `json:"diagnostics"`
	Output      string   `json:"output,omitempty"` // the end of it, when the build failed
	// OutputHidden is set when there is output that the caller may not read.
	OutputHidden bool `json:"output_hidden,omitempty"`
}

// Building reports whether it goes on.
func (d Deployment) Building() bool { return d.Status == "building" }

// Deployments lists the deployments of a project, newest first. An empty
// environment means all, limit 0 the default, and before 0 the newest.
func (c *Client) Deployments(ctx context.Context, project, environment string, limit, before int) ([]Deployment, error) {
	q := url.Values{}
	if environment != "" {
		q.Set("environment", environment)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if before > 0 {
		q.Set("before", strconv.Itoa(before))
	}
	path := projectPath(project) + "/deployments"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return ask[[]Deployment](ctx, c, http.MethodGet, path, nil)
}

// Deployment returns one deployment by its id.
func (c *Client) Deployment(ctx context.Context, project, id string) (DeploymentDetail, error) {
	return ask[DeploymentDetail](ctx, c, http.MethodGet, projectPath(project)+"/deployments/"+url.PathEscape(id), nil)
}

// WaitDeployment asks for a deployment until it is over. progress is called with
// each new status. The error is only about asking: look at Status for the result.
func (c *Client) WaitDeployment(ctx context.Context, project, id string, every time.Duration, progress func(status string)) (DeploymentDetail, error) {
	last := ""
	for {
		d, err := c.Deployment(ctx, project, id)
		if err != nil {
			return d, err
		}
		if d.Status != last && progress != nil {
			progress(d.Status)
		}
		if last = d.Status; !d.Building() {
			return d, nil
		}
		select {
		case <-ctx.Done():
			return d, ctx.Err()
		case <-time.After(every):
		}
	}
}

// Rollback serves an earlier deployment of an environment again. Without a
// deployment it is the last one with another release.
func (c *Client) Rollback(ctx context.Context, project, environment, deployment string) (Deployment, error) {
	in := map[string]string{}
	if deployment != "" {
		in["deployment"] = deployment
	}
	return ask[Deployment](ctx, c, http.MethodPost, projectPath(project)+"/environments/"+url.PathEscape(environment)+"/rollback", in)
}

// Promote serves in environment what the stage before it, from, serves.
// deployment is what the caller saw there: if it is another one by now, the
// answer is an APIError of status 409.
func (c *Client) Promote(ctx context.Context, project, environment, from, deployment string) (Deployment, error) {
	return ask[Deployment](ctx, c, http.MethodPost, projectPath(project)+"/environments/"+url.PathEscape(environment)+"/promote",
		map[string]string{"from": from, "deployment": deployment})
}

// Stack is the state of the services that Cactus runs on.
type Stack struct {
	Version  string    `json:"version,omitempty"`
	Checked  time.Time `json:"checked_at"`
	Services []Service `json:"services"`
}

// Service is one of them.
type Service struct {
	Name   string  `json:"name"`
	State  string  `json:"state"` // ok, down or not_set_up
	TookMS float64 `json:"took_ms"`
	Needed string  `json:"needed_for"`
}

// Stack asks how the services are. Only administrators may.
func (c *Client) Stack(ctx context.Context) (Stack, error) {
	return ask[Stack](ctx, c, http.MethodGet, "/stack", nil)
}

// HasDeployments reports whether the platform records deployments, and so knows
// deployments to a chosen environment. It needs no rights.
func (c *Client) HasDeployments(ctx context.Context) (bool, error) {
	_, err := c.Stack(ctx) // it came with them, and refuses instead of hiding
	var api *APIError
	if errors.As(err, &api) {
		if api.NoRoute() {
			return false, nil
		}
		if api.Status == http.StatusForbidden {
			return true, nil
		}
	}
	return err == nil, err
}
