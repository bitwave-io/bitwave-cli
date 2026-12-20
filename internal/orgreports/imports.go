package orgreports

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
)

type ImportUserPointer struct {
	UserID string `json:"userId"`
	Name   string `json:"name"`
	Email  string `json:"email,omitempty"`
}

type ImportRowErrorCount struct {
	Validate int `json:"validate"`
	Run      int `json:"run"`
}

// ImportRecord mirrors the manual transaction import shown at /import.
type ImportRecord struct {
	ID              string               `json:"id"`
	Status          string               `json:"status"`
	CreatedMS       int64                `json:"createdMS,omitempty"`
	Progress        *float64             `json:"progress,omitempty"`
	ImportErrors    []string             `json:"importErrors,omitempty"`
	CreatedByUser   *ImportUserPointer   `json:"createdByUser,omitempty"`
	RowErrorCount   *ImportRowErrorCount `json:"rowErrorCount,omitempty"`
	WarningRowCount *int                 `json:"warningRowCount,omitempty"`
	RowsImported    *int                 `json:"rowsImported,omitempty"`
	RowsTotal       *int                 `json:"rowsTotal,omitempty"`
}

type ImportsPage struct {
	Items []ImportRecord `json:"items"`
	Total int            `json:"total"`
}

type CreateImportResult struct {
	ID            string `json:"id"`
	FileUploadURL string `json:"fileUploadUrl"`
}

type ImportRowError struct {
	RowIndex *int     `json:"rowIndex"`
	RowID    string   `json:"rowId,omitempty"`
	Stage    string   `json:"stage,omitempty"`
	Errors   []string `json:"errors"`
}

type ImportPreviewLine struct {
	Index     *int           `json:"index"`
	Errors    []string       `json:"errors,omitempty"`
	HasErrors bool           `json:"hasErrors"`
	Data      map[string]any `json:"data,omitempty"`
}

func (c *Client) ImportsPage(ctx context.Context, orgID string, offset, limit int) (*ImportsPage, error) {
	var response struct {
		Page *ImportsPage `json:"importsPage"`
	}
	if err := c.postCommand(ctx, orgID, "cli-imports-page-query", map[string]any{"offset": offset, "limit": limit}, &response); err != nil {
		return nil, err
	}
	if response.Page == nil {
		return nil, errors.New("importsPage response was empty")
	}
	return response.Page, nil
}

func (c *Client) Import(ctx context.Context, orgID, importID string) (*ImportRecord, error) {
	var response struct {
		Import *ImportRecord `json:"getImport"`
	}
	if err := c.postCommand(ctx, orgID, "cli-import-status-query", map[string]any{"id": importID}, &response); err != nil {
		return nil, err
	}
	if response.Import == nil || response.Import.ID == "" {
		return nil, fmt.Errorf("import %q was not found", importID)
	}
	return response.Import, nil
}

func (c *Client) CreateImport(ctx context.Context, orgID string) (*CreateImportResult, error) {
	var response struct {
		Import *CreateImportResult `json:"createImport"`
	}
	if err := c.postCommand(ctx, orgID, "cli-create-import-mutation", map[string]any{}, &response); err != nil {
		return nil, err
	}
	if response.Import == nil || response.Import.ID == "" || response.Import.FileUploadURL == "" {
		return nil, errors.New("create import response did not include an id and upload URL")
	}
	return response.Import, nil
}

func (c *Client) ValidateImport(ctx context.Context, orgID, importID string) error {
	return c.importMutation(ctx, "cli-validate-import-mutation", orgID, importID, "validateImport")
}

func (c *Client) RunImport(ctx context.Context, orgID, importID string) error {
	return c.importMutation(ctx, "cli-run-import-mutation", orgID, importID, "runImport")
}

func (c *Client) importMutation(ctx context.Context, command, orgID, importID, field string) error {
	var result map[string]string
	if err := c.postCommand(ctx, orgID, command, map[string]any{"id": importID}, &result); err != nil {
		return err
	}
	if result[field] != importID || importID == "" {
		return fmt.Errorf("%s response did not confirm the import id", field)
	}
	return nil
}

func (c *Client) ImportRowErrors(ctx context.Context, orgID, importID, stage string, offset, limit int) ([]ImportRowError, error) {
	var response struct {
		Import *struct {
			RowErrors []ImportRowError `json:"rowErrors"`
		} `json:"getImport"`
	}
	body := map[string]any{"id": importID, "stage": stage, "offset": offset, "limit": limit}
	if err := c.postCommand(ctx, orgID, "cli-import-row-errors-query", body, &response); err != nil {
		return nil, err
	}
	if response.Import == nil {
		return nil, fmt.Errorf("import %q was not found", importID)
	}
	return response.Import.RowErrors, nil
}

// ImportPreview exposes the legacy /import review rows. Temporal v2 imports
// intentionally return an empty list because validation is their pre-commit review.
func (c *Client) ImportPreview(ctx context.Context, orgID, importID string) (string, []ImportPreviewLine, error) {
	var response struct {
		Import *struct {
			ID           string              `json:"id"`
			Status       string              `json:"status"`
			PreviewLines []ImportPreviewLine `json:"previewLines"`
		} `json:"getImport"`
	}
	if err := c.postCommand(ctx, orgID, "cli-import-preview-query", map[string]any{"id": importID}, &response); err != nil {
		return "", nil, err
	}
	if response.Import == nil {
		return "", nil, fmt.Errorf("import %q was not found", importID)
	}
	return response.Import.Status, response.Import.PreviewLines, nil
}

// UploadImportFile streams a CSV to the signed URL returned by CreateImport.
// Authentication is deliberately omitted: the URL signature is the credential.
func (c *Client) UploadImportFile(ctx context.Context, uploadURL, path string) error {
	parsed, err := url.Parse(uploadURL)
	if err != nil || !allowedImportUploadURL(parsed) {
		return errors.New("import service returned an invalid signed upload URL")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	return c.UploadImportReader(ctx, uploadURL, file, info.Size())
}

// UploadImportReader uploads an already-opened invocation-scoped input. The
// caller owns the reader and its lifetime; this method never resolves a path.
func (c *Client) UploadImportReader(ctx context.Context, uploadURL string, reader io.Reader, size int64) error {
	parsed, err := url.Parse(uploadURL)
	if err != nil || !allowedImportUploadURL(parsed) {
		return errors.New("import service returned an invalid signed upload URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, uploadURL, reader)
	if err != nil {
		return errors.New("build signed import upload request")
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "text/csv")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		// Do not expose the signed query string in an error or log.
		return fmt.Errorf("upload CSV to %s: request failed", parsed.Host)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("upload CSV to %s: HTTP %d", parsed.Host, resp.StatusCode)
	}
	return nil
}

func allowedImportUploadURL(parsed *url.URL) bool {
	if parsed == nil || parsed.Host == "" || parsed.User != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	if parsed.Scheme == "https" && host == "storage.googleapis.com" {
		return true
	}
	// Local/self-hosted development may use an upload emulator. Never allow an
	// insecure non-loopback destination for a user-provided CSV.
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
