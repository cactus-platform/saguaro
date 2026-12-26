package cactus

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"time"
)

// Project is what the API reports about an uploaded project.
type Project struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// Upload sends a zip archive. With an empty id a new project named name is
// created; otherwise a new revision of project id is uploaded.
func (c *Client) Upload(ctx context.Context, name, id string, archive io.Reader) (Project, error) {
	return c.UploadProgress(ctx, name, id, archive, nil)
}

// UploadProgress is Upload that calls progress, when it is not nil, with the
// bytes sent and their total. After a redirect it starts again from 0.
func (c *Client) UploadProgress(ctx context.Context, name, id string, archive io.Reader, progress func(sent, total int64)) (Project, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if id != "" {
		_ = mw.WriteField("platform.cactus.repository.id", id)
	} else {
		_ = mw.WriteField("platform.cactus.repository.name", name)
	}
	fw, err := mw.CreateFormFile("platform.cactus.repository.source", "source.zip")
	if err != nil {
		return Project{}, err
	}
	if _, err := io.Copy(fw, archive); err != nil {
		return Project{}, err
	}
	mw.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/api/v1/repositories/"), &body)
	if err != nil {
		return Project{}, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if progress != nil {
		req.GetBody = func() (io.ReadCloser, error) {
			return &counted{r: bytes.NewReader(body.Bytes()), total: int64(body.Len()), progress: progress}, nil
		}
		req.Body, _ = req.GetBody()
	}
	var out struct {
		Status     string  `json:"status"`
		Repository Project `json:"repository"`
	}
	if err := c.call(req, &out); err != nil {
		return Project{}, err
	}
	p := out.Repository
	if p.Status == "" {
		p.Status = out.Status
	}
	return p, nil
}

// counted tells how much of a request was read, to be sent.
type counted struct {
	r           *bytes.Reader
	sent, total int64
	progress    func(sent, total int64)
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.sent += int64(n)
		c.progress(c.sent, c.total)
	}
	return n, err
}

func (c *counted) Close() error { return nil }

func projectPath(id string) string { return "/repositories/" + url.PathEscape(id) }

// Status returns a project with its current build status.
func (c *Client) Status(ctx context.Context, id string) (Project, error) {
	return ask[Project](ctx, c, http.MethodGet, projectPath(id), nil)
}

// WaitReady polls until the project's build finishes. It returns an error when
// the build failed or ctx ended; progress is called with each new status.
func (c *Client) WaitReady(ctx context.Context, id string, every time.Duration, progress func(status string)) error {
	last := ""
	for {
		p, err := c.Status(ctx, id)
		if err != nil {
			return err
		}
		if p.Status != last {
			last = p.Status
			if progress != nil {
				progress(p.Status)
			}
		}
		switch p.Status {
		case "ready":
			return nil
		case "failed":
			return errors.New("the build failed (see the API logs or the commit status for the reason)")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(every):
		}
	}
}

// ListProjects lists every project.
func (c *Client) ListProjects(ctx context.Context) ([]Project, error) {
	return ask[[]Project](ctx, c, http.MethodGet, "/repositories/", nil)
}

// CreateProject creates a project without code.
func (c *Client) CreateProject(ctx context.Context, name string) (Project, error) {
	out, err := ask[struct {
		Repository Project `json:"repository"`
	}](ctx, c, http.MethodPost, "/repositories/", map[string]string{"name": name})
	return out.Repository, err
}

// RenameProject changes the name of a project.
func (c *Client) RenameProject(ctx context.Context, id, name string) (Project, error) {
	return ask[Project](ctx, c, http.MethodPatch, projectPath(id), map[string]string{"name": name})
}

// DeleteProject deletes a project and everything it owns. force deletes it even
// while a build is running.
func (c *Client) DeleteProject(ctx context.Context, id string, force bool) error {
	path := projectPath(id)
	if force {
		path += "?force=true"
	}
	return c.Do(ctx, http.MethodDelete, path, nil, nil)
}

// Bind ties a project to a repository at a git provider.
func (c *Client) Bind(ctx context.Context, id, provider, owner, name string) error {
	return c.Do(ctx, http.MethodPut, "/bindings/"+url.PathEscape(id), map[string]string{"provider": provider, "owner": owner, "name": name}, nil)
}

// Remote is the repository at a Git provider that a project is bound to.
type Remote struct {
	Provider string `json:"provider"`
	Owner    string `json:"owner"`
	Name     string `json:"name"`
}

func (r Remote) String() string { return r.Provider + ":" + r.Owner + "/" + r.Name }

// Binding returns what a project is bound to. Without a binding, the error is an
// APIError of status 404.
func (c *Client) Binding(ctx context.Context, id string) (Remote, error) {
	return ask[Remote](ctx, c, http.MethodGet, "/bindings/"+url.PathEscape(id), nil)
}

// Environment is an environment, tag or preview and the functions it serves.
type Environment struct {
	Name      string     `json:"name"`
	Kind      string     `json:"kind"`
	UpdatedAt time.Time  `json:"updated_at"`
	ExpiresAt *time.Time `json:"expires_at"`
	Functions []Function `json:"functions"`
}

// Function is one function of an environment.
type Function struct {
	Name   string   `json:"name"`
	Routes []string `json:"routes"` // "GET /orders/{id}"
}

// Environments lists what a project serves.
func (c *Client) Environments(ctx context.Context, id string) ([]Environment, error) {
	return ask[[]Environment](ctx, c, http.MethodGet, projectPath(id)+"/environments", nil)
}

// Environment returns one environment, tag or preview of a project.
func (c *Client) Environment(ctx context.Context, id, name string) (Environment, error) {
	return ask[Environment](ctx, c, http.MethodGet, projectPath(id)+"/environments/"+url.PathEscape(name), nil)
}
