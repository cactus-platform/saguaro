package cactus

import (
	"context"
	"net/http"
	"net/url"
)

// Setting is a number of the platform, the value that applies and where it comes from.
type Setting struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	From    string `json:"from"`
	Maximum string `json:"max"`
	About   string `json:"about"`
}

// settingPath addresses one setting, or all when key is empty. An empty project
// means the platform; most means the maximum instead of the value.
func settingPath(key, project string, most bool) string {
	path, q := "/settings", url.Values{}
	if key != "" {
		path += "/" + url.PathEscape(key)
	}
	if project != "" {
		q.Set("project", project)
	}
	if most {
		q.Set("max", "true")
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return path
}

// Settings lists the settings of a project, or of the platform when project is empty.
func (c *Client) Settings(ctx context.Context, project string) ([]Setting, error) {
	return ask[[]Setting](ctx, c, http.MethodGet, settingPath("", project, false), nil)
}

// SetSetting changes a setting and returns all of them. With most, it changes
// the maximum that projects may ask for.
func (c *Client) SetSetting(ctx context.Context, key, value, project string, most bool) ([]Setting, error) {
	return ask[[]Setting](ctx, c, http.MethodPut, settingPath(key, project, most), map[string]string{"value": value})
}

// ResetSetting undoes SetSetting.
func (c *Client) ResetSetting(ctx context.Context, key, project string, most bool) ([]Setting, error) {
	return ask[[]Setting](ctx, c, http.MethodDelete, settingPath(key, project, most), nil)
}
