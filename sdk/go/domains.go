package cactus

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// Domain is a host of a project, whose functions answer there once it is verified.
type Domain struct {
	Host        string     `json:"host"`
	Environment string     `json:"environment"`
	VerifiedAt  *time.Time `json:"verified_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	// Record is what the DNS has to say first. Nil once the domain is verified.
	Record *DNSRecord `json:"record,omitempty"`
}

// DNSRecord is a line to add at whoever runs the DNS of a domain.
type DNSRecord struct {
	Type  string `json:"type"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

func domainsPath(id string) string { return projectPath(id) + "/domains" }

// Domains lists the domains of a project.
func (c *Client) Domains(ctx context.Context, id string) ([]Domain, error) {
	return ask[[]Domain](ctx, c, http.MethodGet, domainsPath(id), nil)
}

// AddDomain lets a host lead to an environment once VerifyDomain succeeded, or gives a
// domain of the project another environment. trust skips the proof, for administrators.
func (c *Client) AddDomain(ctx context.Context, id, host, environment string, trust bool) (Domain, error) {
	return ask[Domain](ctx, c, http.MethodPost, domainsPath(id), map[string]any{"host": host, "environment": environment, "trust": trust})
}

// VerifyDomain asks the platform to read the DNS record. Without it the error is an
// APIError of status 409.
func (c *Client) VerifyDomain(ctx context.Context, id, host string) (Domain, error) {
	return ask[Domain](ctx, c, http.MethodPost, domainsPath(id)+"/"+url.PathEscape(host)+"/verify", nil)
}

// RemoveDomain takes a domain from a project.
func (c *Client) RemoveDomain(ctx context.Context, id, host string) error {
	return c.Do(ctx, http.MethodDelete, domainsPath(id)+"/"+url.PathEscape(host), nil, nil)
}
