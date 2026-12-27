package cactus

import (
	"context"
	"net/http"
	"net/url"
)

// Param is one argument of a function.
type Param struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
}

// Entry is a way to call a function, such as http with its method and path.
type Entry struct {
	Kind   string            `json:"kind"`
	Params map[string]string `json:"params,omitempty"`
}

// Resources are the limits of an instance. Empty ones are those of the platform.
type Resources struct {
	CPU            string `json:"cpu,omitempty"`
	Memory         string `json:"memory,omitempty"`
	Timeout        string `json:"timeout,omitempty"`
	MaxConcurrency int    `json:"max_concurrency,omitempty"`
}

// FunctionDetail is a function as an environment serves it. What follows
// Callable is only there for those who may get the function: see Known.
type FunctionDetail struct {
	Project struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"project"`
	Environment string   `json:"environment"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Args        []Param  `json:"args"`
	Raw         bool     `json:"raw,omitempty"` // it reads the request itself
	Routes      []string `json:"routes"`
	Callable    bool     `json:"callable"` // by you

	Version    string    `json:"version,omitempty"`
	Visibility []string  `json:"visibility,omitempty"`
	Scopes     []string  `json:"scopes,omitempty"`
	Network    string    `json:"network,omitempty"`
	Isolation  string    `json:"isolation,omitempty"`
	Warm       int       `json:"warm,omitempty"`
	Resources  Resources `json:"resources,omitzero"`
	File       string    `json:"file,omitempty"`
	Line       int       `json:"line,omitempty"`
	Stateful   bool      `json:"stateful,omitempty"`
	Return     string    `json:"return,omitempty"`
	// Entries and Middlewares are nil on platforms that do not tell them, and empty
	// when there are none. Groups are the Middlewares that run at the same time.
	Entries          []Entry    `json:"entries,omitempty"`
	Auth             string     `json:"auth,omitempty"`
	Middlewares      []string   `json:"middlewares,omitempty"`
	MiddlewareGroups [][]string `json:"middleware_groups,omitempty"`
	Cache            string     `json:"cache,omitempty"`
	Vary             []string   `json:"vary,omitempty"`
	// Retries is nil for a function that only starts with a request.
	Retries   *int    `json:"retries,omitempty"`
	OnSuccess []Entry `json:"on_success,omitempty"` // where the result of a Run goes
	OnError   []Entry `json:"on_error,omitempty"`
	// Workflow is nil for a function that is none.
	Workflow *Workflow `json:"workflow,omitempty"`
}

// Workflow is several calls whose progress is saved. One with Code decides about its
// steps while it runs, and the others say them in advance.
type Workflow struct {
	Code  bool           `json:"code,omitempty"`
	Steps []WorkflowStep `json:"steps,omitempty"`
}

// WorkflowStep is one call or wait that a workflow has in advance.
type WorkflowStep struct {
	Name    string   `json:"name"`
	After   []string `json:"after,omitempty"`
	If      string   `json:"if,omitempty"`
	Call    string   `json:"call,omitempty"`
	WaitFor *struct {
		Event   string `json:"event"`
		Timeout string `json:"timeout,omitempty"`
	} `json:"wait_for,omitempty"`
	OnError string `json:"on_error,omitempty"`
}

// Known reports whether the platform told what a call goes through.
func (f FunctionDetail) Known() bool { return f.Middlewares != nil }

// Functions lists what you may see or call in an environment. An empty project
// means all, and an empty environment prod.
//
// With details it asks for the settings of each too, which older platforms do not
// return in a list.
func (c *Client) Functions(ctx context.Context, project, environment string, details bool) ([]FunctionDetail, error) {
	q := url.Values{}
	if project != "" {
		q.Set("project", project)
	}
	if environment != "" {
		q.Set("environment", environment)
	}
	if details {
		q.Set("details", "true")
	}
	return ask[[]FunctionDetail](ctx, c, http.MethodGet, "/functions/?"+q.Encode(), nil)
}

// Function returns one function with its settings.
func (c *Client) Function(ctx context.Context, project, environment, name string) (FunctionDetail, error) {
	return ask[FunctionDetail](ctx, c, http.MethodGet, "/functions/"+url.PathEscape(project)+"/"+url.PathEscape(environment)+"/"+url.PathEscape(name), nil)
}

// End is a function on one side of a link. When it is Hidden you may not see it,
// and it has no name.
type End struct {
	Project     string `json:"project,omitempty"`
	Environment string `json:"environment,omitempty"`
	Function    string `json:"function,omitempty"`
	Hidden      bool   `json:"hidden,omitempty"`
}

// Link sums up the calls that one function made to another.
type Link struct {
	From   End     `json:"from"`
	To     End     `json:"to"`
	Calls  uint64  `json:"calls"`
	Errors uint64  `json:"errors"`
	P95    float64 `json:"p95_us"`
}

// Map is which functions of a project call each other, and others.
type Map struct {
	Functions []Stat `json:"functions"`
	Links     []Link `json:"links"`
}

// Map reads who called whom since p.Since, 15 minutes ago by default and 24 hours
// at most.
func (c *Client) Map(ctx context.Context, p Past) (Map, error) {
	return ask[Map](ctx, c, http.MethodGet, "/telemetry/map"+Past{Project: p.Project, Environment: p.Environment, Since: p.Since}.query(), nil)
}
