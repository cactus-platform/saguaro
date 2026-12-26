package cactus

import (
	"context"
	"net/http"
	"net/url"
)

func envPath(project, environment string) string {
	return "/env/" + url.PathEscape(project) + "/" + url.PathEscape(environment)
}

// EnvNames lists the variable names stored for an environment (never values).
func (c *Client) EnvNames(ctx context.Context, project, environment string) ([]string, error) {
	out, err := ask[struct {
		Names []string `json:"names"`
	}](ctx, c, http.MethodGet, envPath(project, environment), nil)
	return out.Names, err
}

// SetEnv stores a variable and returns its new version.
func (c *Client) SetEnv(ctx context.Context, project, environment, name, value string) (string, error) {
	out, err := ask[struct {
		Version string `json:"version"`
	}](ctx, c, http.MethodPut, envPath(project, environment)+"/"+url.PathEscape(name), map[string]string{"value": value})
	return out.Version, err
}

// UnsetEnv removes a variable.
func (c *Client) UnsetEnv(ctx context.Context, project, environment, name string) error {
	return c.Do(ctx, http.MethodDelete, envPath(project, environment)+"/"+url.PathEscape(name), nil, nil)
}

// RetireEnv retires an environment, and with purge also deletes its secrets.
// It returns how many secrets were removed.
func (c *Client) RetireEnv(ctx context.Context, project, environment string, purge bool) (int, error) {
	path := envPath(project, environment)
	if purge {
		path += "?secrets=true"
	}
	out, err := ask[struct {
		Removed int `json:"secrets_removed"`
	}](ctx, c, http.MethodDelete, path, nil)
	return out.Removed, err
}
