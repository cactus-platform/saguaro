package cactus

import (
	"context"
	"net/http"
	"net/url"
)

// Token describes an API token. Secret is only set by CreateToken.
type Token struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Prefix    string   `json:"prefix"`
	Scopes    []string `json:"scopes"`
	Project   string   `json:"project"`
	Revoked   bool     `json:"revoked"`
	ExpiresAt string   `json:"expires_at"`
	Secret    string   `json:"token,omitempty"`
}

// TokenRequest creates a token.
type TokenRequest struct {
	Name      string   `json:"name"`
	Scopes    []string `json:"scopes"`
	Project   string   `json:"project,omitempty"`
	ExpiresIn string   `json:"expires_in,omitempty"`
}

// CreateToken creates a token; the secret is only returned here.
func (c *Client) CreateToken(ctx context.Context, in TokenRequest) (Token, error) {
	return ask[Token](ctx, c, http.MethodPost, "/tokens/", in)
}

// ListTokens lists tokens (never their secrets).
func (c *Client) ListTokens(ctx context.Context) ([]Token, error) {
	return ask[[]Token](ctx, c, http.MethodGet, "/tokens/", nil)
}

// RevokeToken revokes a token.
func (c *Client) RevokeToken(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodDelete, "/tokens/"+url.PathEscape(id), nil, nil)
}

// PersonalToken is a token of a user. Token is its secret, only when created.
type PersonalToken struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Prefix  string `json:"prefix"`
	Revoked bool   `json:"revoked"`
	Token   string `json:"token,omitempty"`
}

// owner is the path of a user, or of the caller when user is empty.
func owner(user string) string {
	if user == "" {
		return "/me"
	}
	return "/users/" + url.PathEscape(user)
}

// CreatePersonalToken creates a token of a user, or of the caller when user is
// empty. An empty expiresIn means that it never expires.
func (c *Client) CreatePersonalToken(ctx context.Context, user, name, expiresIn string) (PersonalToken, error) {
	return ask[PersonalToken](ctx, c, http.MethodPost, owner(user)+"/tokens", map[string]string{"name": name, "expires_in": expiresIn})
}

// PersonalTokens lists the tokens of a user, or of the caller when user is empty.
func (c *Client) PersonalTokens(ctx context.Context, user string) ([]PersonalToken, error) {
	return ask[[]PersonalToken](ctx, c, http.MethodGet, owner(user)+"/tokens", nil)
}

// RevokePersonalToken revokes a token of a user, or of the caller when user is empty.
func (c *Client) RevokePersonalToken(ctx context.Context, user, id string) error {
	return c.Do(ctx, http.MethodDelete, owner(user)+"/tokens/"+url.PathEscape(id), nil, nil)
}
