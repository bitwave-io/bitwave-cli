package orgreports

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	pathpkg "path"
	"strings"
)

// RawResponse preserves response metadata needed by first-class administrative
// commands. In particular, core-svc uses ETags to protect organization and
// identity settings from lost updates.
type RawResponse struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

const (
	APIServiceCore         = "core"
	APIServiceAPI2         = "api2"
	APIServiceApp          = "app"
	APIServicePlatform     = "platform"
	APIServiceReports      = "reports"
	APIServiceTransactions = "transactions"
)

// RawRequest sends an authenticated request to one of Bitwave's known API
// services. The path must be relative so an organization token can never be
// forwarded to an arbitrary host.
func (c *Client) RawRequest(ctx context.Context, service, method, path string, body any) ([]byte, error) {
	endpoint, err := c.RawEndpoint(service, path)
	if err != nil {
		return nil, err
	}
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		method = http.MethodGet
	}
	return c.doEndpoint(ctx, method, endpoint, body, true)
}

// RawRequestBytes sends an exact request body and caller-provided headers to a
// known Bitwave service. Authentication is still owned by the client.
func (c *Client) RawRequestBytes(ctx context.Context, service, method, path string, body []byte, headers http.Header) ([]byte, error) {
	endpoint, err := c.RawEndpoint(service, path)
	if err != nil {
		return nil, err
	}
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		method = http.MethodGet
	}
	return c.doEndpointBytes(ctx, method, endpoint, body, true, headers)
}

// RawRequestDetailed is RawRequestBytes with status and response headers.
func (c *Client) RawRequestDetailed(ctx context.Context, service, method, path string, body []byte, headers http.Header) (*RawResponse, error) {
	endpoint, err := c.RawEndpoint(service, path)
	if err != nil {
		return nil, err
	}
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		method = http.MethodGet
	}
	return c.doEndpointBytesDetailed(ctx, method, endpoint, body, true, headers)
}

// RawEndpoint resolves a relative API path against a fixed Bitwave service.
// It is exported so the CLI can show the exact request during a dry run.
func (c *Client) RawEndpoint(service, path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("API path is required")
	}
	relative, err := url.Parse(path)
	if err != nil {
		return "", fmt.Errorf("invalid API path: %w", err)
	}
	if relative.IsAbs() || relative.Host != "" || strings.HasPrefix(path, "//") {
		return "", errors.New("API path must be relative; arbitrary URLs are not allowed")
	}
	if relative.Fragment != "" {
		return "", errors.New("API path must not contain a fragment")
	}
	if !strings.HasPrefix(relative.Path, "/") {
		relative.Path = "/" + relative.Path
	}

	// Reject the retired endpoints even through the generic API request command.
	first, _, _ := strings.Cut(strings.TrimPrefix(pathpkg.Clean(relative.Path), "/"), "/")
	if strings.EqualFold(first, "graphql") || strings.EqualFold(first, "graphql-reports") {
		return "", errors.New("retired API endpoint: use a typed Bitwave command")
	}
	base, err := c.rawServiceBase(service)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(base, "/") + relative.String(), nil
}

func (c *Client) rawServiceBase(service string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(service)) {
	case "", APIServiceCore:
		return validateRawServiceBase(c.BaseURL, service)
	case APIServiceAPI2:
		return validateRawServiceBase(c.API2URL, service)
	case APIServiceTransactions:
		return validateRawServiceBase(c.TransactionsURL, service)
	case APIServiceApp:
		return validateRawServiceBase(c.AppURL, service)
	case APIServicePlatform, APIServiceReports:
		return validateRawServiceBase(c.ReportsURL, service)
	default:
		return "", fmt.Errorf("unsupported API service %q (use core, api2, app, platform, reports, or transactions)", service)
	}

}

func validateRawServiceBase(base, service string) (string, error) {
	parsed, err := url.Parse(base)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("invalid %s API service URL", service)
	}
	return strings.TrimRight(base, "/"), nil
}
