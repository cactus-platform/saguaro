package cactus

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// Me is the caller, and what they may do.
type Me struct {
	User     string   `json:"user,omitempty"`     // empty for an API token
	Function string   `json:"function,omitempty"` // when a function asks
	Rights   []string `json:"rights"`
	Actions  []string `json:"actions"`
}

// Me tells who the token belongs to.
func (c *Client) Me(ctx context.Context) (Me, error) {
	return ask[Me](ctx, c, http.MethodGet, "/me", nil)
}

// User is a person with an account.
type User struct {
	Name       string     `json:"name"`
	Email      string     `json:"email"`
	DisabledAt *time.Time `json:"disabled_at"`
}

// Group gives its members the roles it has.
type Group struct {
	Name    string   `json:"name"`
	Members []string `json:"members"`
}

// Role is a role that a user or a group has.
type Role struct {
	ID    string `json:"id,omitempty"`
	User  string `json:"user,omitempty"`
	Group string `json:"group,omitempty"`
	Role  string `json:"role"`
	On    string `json:"on,omitempty"`
}

// Limit is the most that the functions of a project may do.
type Limit struct {
	Project string   `json:"project"`
	Allow   []string `json:"allow"`
	Default bool     `json:"default"`
}

// Decision says whether something is allowed, and why.
type Decision struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"`
}

// Users lists the people with an account.
func (c *Client) Users(ctx context.Context) ([]User, error) {
	return ask[[]User](ctx, c, http.MethodGet, "/users", nil)
}

// CreateUser creates an account. The email is optional.
func (c *Client) CreateUser(ctx context.Context, name, email string) error {
	return c.Do(ctx, http.MethodPost, "/users", map[string]string{"name": name, "email": email}, nil)
}

// DisableUser disables an account, or enables it again.
func (c *Client) DisableUser(ctx context.Context, name string, disabled bool) (User, error) {
	return ask[User](ctx, c, http.MethodPatch, "/users/"+url.PathEscape(name), map[string]bool{"disabled": disabled})
}

// Groups lists the groups and their members.
func (c *Client) Groups(ctx context.Context) ([]Group, error) {
	return ask[[]Group](ctx, c, http.MethodGet, "/groups", nil)
}

// CreateGroup creates an empty group.
func (c *Client) CreateGroup(ctx context.Context, name string) error {
	return c.Do(ctx, http.MethodPost, "/groups", map[string]string{"name": name}, nil)
}

// DeleteGroup deletes a group, not its members.
func (c *Client) DeleteGroup(ctx context.Context, name string) error {
	return c.Do(ctx, http.MethodDelete, "/groups/"+url.PathEscape(name), nil, nil)
}

func memberPath(group, user string) string {
	return "/groups/" + url.PathEscape(group) + "/members/" + url.PathEscape(user)
}

// AddMember puts a user in a group.
func (c *Client) AddMember(ctx context.Context, group, user string) error {
	return c.Do(ctx, http.MethodPut, memberPath(group, user), nil, nil)
}

// RemoveMember takes a user out of a group.
func (c *Client) RemoveMember(ctx context.Context, group, user string) error {
	return c.Do(ctx, http.MethodDelete, memberPath(group, user), nil, nil)
}

// Roles lists who has which role on what.
func (c *Client) Roles(ctx context.Context) ([]Role, error) {
	return ask[[]Role](ctx, c, http.MethodGet, "/roles", nil)
}

// GiveRole gives a role to the user or the group in r.
func (c *Client) GiveRole(ctx context.Context, r Role) (Role, error) {
	return ask[Role](ctx, c, http.MethodPost, "/roles", r)
}

// RemoveRole takes a role back.
func (c *Client) RemoveRole(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodDelete, "/roles/"+url.PathEscape(id), nil, nil)
}

func limitPath(project string) string { return "/limits/" + url.PathEscape(project) }

// Limit returns what the functions of a project may do at most.
func (c *Client) Limit(ctx context.Context, project string) (Limit, error) {
	return ask[Limit](ctx, c, http.MethodGet, limitPath(project), nil)
}

// SetLimit replaces the limit of a project. Without allow, its functions may do nothing.
func (c *Client) SetLimit(ctx context.Context, project string, allow []string) (Limit, error) {
	return ask[Limit](ctx, c, http.MethodPut, limitPath(project), map[string][]string{"allow": append([]string{}, allow...)})
}

// ResetLimit gives a project the default limit.
func (c *Client) ResetLimit(ctx context.Context, project string) (Limit, error) {
	return ask[Limit](ctx, c, http.MethodDelete, limitPath(project), nil)
}

// Question is what CheckAccess asks. Only Action is required.
type Question struct {
	Action string
	On     string // a project or a function
	User   string // who asks
	As     string // the function that asks, as project/environment/function
}

// CheckAccess tells whether something is allowed, and why.
func (c *Client) CheckAccess(ctx context.Context, q Question) (Decision, error) {
	v := url.Values{"action": {q.Action}}
	for name, s := range map[string]string{"on": q.On, "user": q.User, "as": q.As} {
		if s != "" {
			v.Set(name, s)
		}
	}
	return ask[Decision](ctx, c, http.MethodGet, "/access?"+v.Encode(), nil)
}
