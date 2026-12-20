package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	op "github.com/bitwave-io/bitwave-cli/internal/operation"

	"github.com/bitwave-io/bitwave-cli/internal/orgreports"
)

type apiRequestFlags struct {
	service     string
	orgID       string
	input       string
	data        string
	bodyFile    string
	contentType string
	query       []string
	headers     []string
	out         string
	yes         bool
	dryRun      bool
	readOnly    bool
}

func newAPICmd() *op.Definition {
	cmd := &op.Definition{
		Use:   "api",
		Short: "Call authenticated Bitwave REST endpoints",
		Long: `Call Bitwave backend operations that do not yet have a typed CLI command.

Only relative paths on known Bitwave services are accepted. The command uses
the active organization and the same automatically refreshed authentication as
the rest of the CLI. Use {org} in a path to insert the selected organization ID.`,
	}
	cmd.AddCommand(newAPIRequestCmd())
	return cmd
}

func newAPIRequestCmd() *op.Definition {
	var f apiRequestFlags
	cmd := &op.Definition{
		Use:   "request METHOD PATH",
		Short: "Send an authenticated request to a Bitwave API service",
		Args:  op.ExactArgs(2),
		RunE: func(cmd *op.Call, args []string) error {
			return runAPIRequest(cmd, args[0], args[1], f)
		},
	}
	cmd.Flags().StringVar(&f.service, "service", orgreports.APIServiceCore, "Bitwave service: core, api2, app, platform, reports, or transactions")
	cmd.Flags().StringVar(&f.orgID, "org", "", "Organization ID override")
	cmd.Flags().StringVarP(&f.input, "input", "i", "", "JSON request body file (`-` reads stdin)")
	cmd.Flags().StringVar(&f.data, "data", "", "Inline JSON request body")
	cmd.Flags().StringVar(&f.bodyFile, "body-file", "", "Exact request body file (`-` reads stdin)")
	cmd.Flags().StringVar(&f.contentType, "content-type", "", "Request content type (defaults to JSON or application/octet-stream)")
	cmd.Flags().StringArrayVar(&f.query, "query", nil, "Query parameter as key=value (repeatable)")
	cmd.Flags().StringArrayVar(&f.headers, "header", nil, "Additional header as name=value (repeatable; authentication headers are refused)")
	cmd.Flags().StringVarP(&f.out, "out", "o", "", "Save the response to a file instead of stdout")
	cmd.Flags().BoolVar(&f.yes, "yes", false, "Confirm a request that may change the organization")
	cmd.Flags().BoolVar(&f.dryRun, "dry-run", false, "Print the exact request without contacting Bitwave")
	cmd.Flags().BoolVar(&f.readOnly, "read-only", false, "Assert that a non-GET endpoint is read-only")
	return cmd
}

func runAPIRequest(cmd *op.Call, method, path string, f apiRequestFlags) error {
	method = strings.ToUpper(strings.TrimSpace(method))
	if !validHTTPMethod(method) {
		return fmt.Errorf("unsupported HTTP method %q", method)
	}
	if countNonEmpty(f.input, f.data, f.bodyFile) > 1 {
		return errors.New("use only one of --input, --data, or --body-file")
	}
	orgID, err := resolveReportOrg(cmd.Context(), f.orgID)
	if err != nil {
		return err
	}
	path = strings.ReplaceAll(path, "{org}", url.PathEscape(orgID))
	path, err = appendAPIQuery(path, f.query)
	if err != nil {
		return err
	}
	body, isJSON, err := readAPIRequestBody(cmd.Context(), f.input, f.data, f.bodyFile, cmd.InOrStdin())
	if err != nil {
		return err
	}
	headers, err := parseAPIHeaders(f.headers)
	if err != nil {
		return err
	}
	if body != nil {
		contentType := f.contentType
		if contentType == "" && isJSON {
			contentType = "application/json"
		}
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		headers.Set("Content-Type", contentType)
	} else if f.contentType != "" {
		headers.Set("Content-Type", f.contentType)
	}
	client := newReportsClient(cmd.Context(), orgID)
	endpoint, err := client.RawEndpoint(f.service, path)
	if err != nil {
		return err
	}
	preview := apiPreview(method, endpoint, f.service, body)
	if len(headers) > 0 {
		preview["headers"] = headers
	}
	if f.dryRun {
		return writeJSON(cmd.OutOrStdout(), mutationEnvelope{SchemaVersion: "1", Status: "preview", Operation: "api-request", Organization: orgID, DryRun: true, Request: preview})
	}
	if apiMethodMayWrite(method) && !f.readOnly && !f.yes {
		return op.NewConfirmationRequired("refusing a request that may change the organization without --yes (or --read-only for a read-only POST)")
	}
	data, err := client.RawRequestBytes(cmd.Context(), f.service, method, path, body, headers)
	if err != nil {
		return fmt.Errorf("Bitwave API request: %w", err)
	}
	return writeAPIResponse(cmd, f.out, data)
}

func validHTTPMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func apiMethodMayWrite(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

func appendAPIQuery(path string, values []string) (string, error) {
	parsed, err := url.Parse(path)
	if err != nil {
		return "", fmt.Errorf("invalid API path: %w", err)
	}
	query := parsed.Query()
	for _, value := range values {
		key, item, ok := strings.Cut(value, "=")
		if !ok || strings.TrimSpace(key) == "" {
			return "", fmt.Errorf("invalid --query %q; expected key=value", value)
		}
		query.Add(strings.TrimSpace(key), item)
	}
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func readAPIRequestBody(ctx context.Context, path, inline, bodyFile string, stdin io.Reader) ([]byte, bool, error) {
	if path == "" && inline == "" && bodyFile == "" {
		return nil, false, nil
	}
	var data []byte
	var err error
	if inline != "" {
		data = []byte(inline)
	} else if bodyFile != "" {
		data, err = readLimitedInput(ctx, bodyFile, stdin, 64<<20)
		if err != nil {
			return nil, false, fmt.Errorf("read API body: %w", err)
		}
		return data, false, nil
	} else {
		data, err = readLimitedInput(ctx, path, stdin, 4<<20)
		if err != nil {
			return nil, false, fmt.Errorf("read API input: %w", err)
		}
	}
	if !json.Valid(data) {
		return nil, false, errors.New("API input must be valid JSON")
	}
	return data, true, nil
}

func countNonEmpty(values ...string) int {
	count := 0
	for _, value := range values {
		if value != "" {
			count++
		}
	}
	return count
}

func parseAPIHeaders(values []string) (http.Header, error) {
	headers := make(http.Header)
	blocked := map[string]bool{"Authorization": true, "Proxy-Authorization": true, "Cookie": true, "Host": true, "Content-Length": true}
	for _, value := range values {
		name, item, ok := strings.Cut(value, "=")
		name = http.CanonicalHeaderKey(strings.TrimSpace(name))
		if !ok || name == "" {
			return nil, fmt.Errorf("invalid --header %q; expected name=value", value)
		}
		if blocked[name] {
			return nil, fmt.Errorf("header %s is managed by the CLI and cannot be overridden", name)
		}
		headers.Add(name, item)
	}
	return headers, nil
}

func readLimitedInput(ctx context.Context, path string, stdin io.Reader, limit int64) ([]byte, error) {
	if path == "-" {
		return readAtMost(stdin, limit)
	}
	file, err := op.RuntimeFrom(ctx).Files.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return readAtMost(file, limit)
}

func readAtMost(reader io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("input exceeds %d bytes", limit)
	}
	return data, nil
}

func commandPreview(orgID, command string, body map[string]any) map[string]any {
	return map[string]any{"method": http.MethodPost, "path": orgreports.CommandPath(orgID, command), "body": body}
}

func apiPreview(method, endpoint, service string, body []byte) map[string]any {
	preview := map[string]any{"method": method, "service": service, "url": endpoint}
	if body != nil {
		preview["bodyBytes"] = len(body)
		var decoded any
		if json.Unmarshal(body, &decoded) == nil {
			preview["body"] = decoded
		}
	}
	return preview
}

func writeAPIResponse(cmd *op.Call, out string, data []byte) error {
	if out != "" && out != "-" {
		if err := writeFileAtomic(cmd.Context(), out, data); err != nil {
			return fmt.Errorf("save API response: %w", err)
		}
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "saved=%s\n", out)
		return nil
	}
	if _, err := cmd.OutOrStdout().Write(data); err != nil {
		return err
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		_, err := fmt.Fprintln(cmd.OutOrStdout())
		return err
	}
	return nil
}
