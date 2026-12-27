package cactus

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	// Stages are its environments in the order of cactus.yaml, deployed or not.
	// Only Status returns them.
	Stages []string `json:"stages,omitempty"`
}

// Upload sends a zip archive. With an empty id a new project named name is
// created; otherwise a new revision of project id is uploaded.
func (c *Client) Upload(ctx context.Context, name, id string, archive io.Reader) (Project, error) {
	up, err := c.Deploy(ctx, Source{Name: name, Project: id}, archive)
	return up.Project, err
}

// Source says what an archive is and where it goes. Everything is optional but
// one of Name and Project.
type Source struct {
	Name    string // of a new project
	Project string // id of an existing one
	// Environment is one that cactus.yaml declares. When empty, Cactus chooses the
	// main one. Platforms that know no deployments ignore it: see HasDeployments.
	Environment string
	Commit, Ref string // of the directory, to show in the history
	Dirty       bool   // it has changes that are not in Commit
	// Rebuild builds every image again, also of functions that did not change.
	// Platforms from before signatures ignore it.
	Rebuild bool
	// Progress is called with the bytes sent and their total. After a redirect it
	// starts again from 0.
	Progress func(sent, total int64)
}

// Uploaded is the answer to an archive.
type Uploaded struct {
	Project Project
	// Deployment is the id to follow, empty when the platform does not tell.
	Deployment string
	// Files is how many files the archive has, and Sent how many of them were sent.
	// Only DeployChanged fills them in.
	Files, Sent int
}

// DeployChanged is Deploy, but sends only the files that the platform does not have
// from earlier uploads. For a new project, and on an older platform, that is all.
func (c *Client) DeployChanged(ctx context.Context, s Source, archive []byte) (Uploaded, error) {
	files, err := readZip(archive)
	if err != nil {
		return Uploaded{}, err
	}
	all := func() (Uploaded, error) {
		up, err := c.Deploy(ctx, s, bytes.NewReader(archive))
		up.Files, up.Sent = len(files), len(files)
		return up, err
	}
	if s.Project == "" || len(files) == 0 {
		return all()
	}
	manifest := map[string]string{}
	for _, f := range files {
		manifest[f.name] = f.hash
	}
	answer, err := ask[struct {
		Missing []string `json:"missing"`
	}](ctx, c, http.MethodPost, projectPath(s.Project)+"/missing-files", map[string]any{"environment": s.Environment, "files": manifest})
	var api *APIError
	if errors.As(err, &api) && api.NoRoute() || err == nil && len(answer.Missing) == len(files) {
		return all()
	}
	if err != nil {
		return Uploaded{}, err
	}
	missing := map[string]bool{}
	for _, name := range answer.Missing {
		missing[name] = true
	}
	part, err := writeZip(files, missing)
	if err != nil {
		return Uploaded{}, err
	}
	list, err := json.Marshal(manifest)
	if err != nil {
		return Uploaded{}, err
	}
	up, err := c.deploy(ctx, s, bytes.NewReader(part), string(list))
	if errors.As(err, &api) && api.Code == "files_missing" {
		return all() // they were dropped in the meantime
	}
	up.Files, up.Sent = len(files), len(missing)
	return up, err
}

type zipped struct {
	name, hash string
	data       []byte
}

func readZip(archive []byte) ([]zipped, error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, err
	}
	var out []zipped
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(data)
		out = append(out, zipped{f.Name, hex.EncodeToString(sum[:]), data})
	}
	return out, nil
}

func writeZip(files []zipped, only map[string]bool) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		if !only[f.name] {
			continue
		}
		w, err := zw.Create(f.name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.data); err != nil {
			return nil, err
		}
	}
	err := zw.Close()
	return buf.Bytes(), err
}

// Deploy sends a zip archive.
func (c *Client) Deploy(ctx context.Context, s Source, archive io.Reader) (Uploaded, error) {
	return c.deploy(ctx, s, archive, "")
}

// deploy sends an archive. With a manifest, that only has a part of the files.
func (c *Client) deploy(ctx context.Context, s Source, archive io.Reader, manifest string) (Uploaded, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fields := [][2]string{{"repository.name", s.Name}, {"deployment.environment", s.Environment}, {"deployment.commit", s.Commit}, {"deployment.ref", s.Ref}, {"repository.manifest", manifest}}
	if s.Project != "" {
		fields[0] = [2]string{"repository.id", s.Project}
	}
	if s.Dirty {
		fields = append(fields, [2]string{"deployment.dirty", "true"})
	}
	if s.Rebuild {
		fields = append(fields, [2]string{"deployment.rebuild", "true"})
	}
	for _, f := range fields {
		if f[1] != "" {
			_ = mw.WriteField("platform.cactus."+f[0], f[1])
		}
	}
	fw, err := mw.CreateFormFile("platform.cactus.repository.source", "source.zip")
	if err != nil {
		return Uploaded{}, err
	}
	if _, err := io.Copy(fw, archive); err != nil {
		return Uploaded{}, err
	}
	mw.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/api/v1/repositories/"), &body)
	if err != nil {
		return Uploaded{}, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if s.Progress != nil {
		req.GetBody = func() (io.ReadCloser, error) {
			return &counted{r: bytes.NewReader(body.Bytes()), total: int64(body.Len()), progress: s.Progress}, nil
		}
		req.Body, _ = req.GetBody()
	}
	var out struct {
		Status     string  `json:"status"`
		Repository Project `json:"repository"`
		Deployment string  `json:"deployment"`
	}
	if err := c.call(req, &out); err != nil {
		return Uploaded{}, err
	}
	p := out.Repository
	if p.Status == "" {
		p.Status = out.Status
	}
	return Uploaded{Project: p, Deployment: out.Deployment}, nil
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

// Unbind removes the binding, and returns what it was.
func (c *Client) Unbind(ctx context.Context, id string) (Remote, error) {
	return ask[Remote](ctx, c, http.MethodDelete, "/bindings/"+url.PathEscape(id), nil)
}

// Environment is an environment, tag or preview and the functions it serves.
type Environment struct {
	Name      string     `json:"name"`
	Kind      string     `json:"kind"`
	UpdatedAt time.Time  `json:"updated_at"`
	ExpiresAt *time.Time `json:"expires_at"`
	Functions []Function `json:"functions"`
	// Deployment is what it serves. Nil on platforms that do not tell, and for
	// what was deployed before they did.
	Deployment *Deployment `json:"deployment,omitempty"`
	Stage      int         `json:"stage,omitempty"`      // its position among the stages, from 1
	Restricted bool        `json:"restricted,omitempty"` // it serves real users
	// Addresses are where its functions answer, the nicest first. One without a host is a path of the platform.
	Addresses []string `json:"addresses,omitempty"`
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
