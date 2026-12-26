package cactus

import "context"

// Platform is what an installation of Cactus says about itself.
type Platform struct {
	Version string `json:"version"`
	CLI     struct {
		Recommended string `json:"recommended"` // the version of the CLI to use with it
	} `json:"cli"`
}

// Platform asks the platform for its version. It needs no token. Older
// platforms answer with an APIError of status 404.
func (c *Client) Platform(ctx context.Context) (Platform, error) {
	return ask[Platform](ctx, c, "GET", "/version", nil)
}
