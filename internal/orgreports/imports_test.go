package orgreports

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestManualImportContractsAndSignedUpload(t *testing.T) {
	var mu sync.Mutex
	operations := []string{}
	uploadHadAuthorization := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/upload" {
			uploadHadAuthorization = r.Header.Get("Authorization") != ""
			if r.Method != http.MethodPut || r.Header.Get("Content-Type") != "text/csv" {
				t.Fatalf("upload method=%s content-type=%q", r.Method, r.Header.Get("Content-Type"))
			}
			return
		}
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		readCommandBody(t, r)
		mu.Lock()
		operations = append(operations, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/v3/orgs/org-1/commands/cli-imports-page-query":
			_, _ = w.Write([]byte(`{"importsPage":{"items":[{"id":"imp-1","status":"completed","createdMS":10}],"total":1}}`))
		case "/v3/orgs/org-1/commands/cli-import-status-query":
			_, _ = w.Write([]byte(`{"getImport":{"id":"imp-1","status":"ready-to-import","rowErrorCount":{"validate":0,"run":0},"warningRowCount":0}}`))
		case "/v3/orgs/org-1/commands/cli-create-import-mutation":
			_, _ = w.Write([]byte(`{"createImport":{"id":"imp-1","fileUploadUrl":"` + serverURLForRequest(r) + `/upload?signature=secret"}}`))
		case "/v3/orgs/org-1/commands/cli-validate-import-mutation":
			_, _ = w.Write([]byte(`{"validateImport":"imp-1"}`))
		case "/v3/orgs/org-1/commands/cli-run-import-mutation":
			_, _ = w.Write([]byte(`{"runImport":"imp-1"}`))
		case "/v3/orgs/org-1/commands/cli-import-row-errors-query":
			_, _ = w.Write([]byte(`{"getImport":{"rowErrors":[{"rowIndex":2,"rowId":"r3","stage":"validate","errors":["bad ticker"]}]}}`))
		case "/v3/orgs/org-1/commands/cli-import-preview-query":
			_, _ = w.Write([]byte(`{"getImport":{"id":"imp-1","status":"preview-ready","previewLines":[{"index":0,"hasErrors":false,"errors":[],"data":{"id":"txn-1"}}]}}`))
		default:
			t.Fatalf("operation = %q", r.URL.Path)
		}
	}))
	defer server.Close()

	client := New(server.URL, func() (string, error) { return "token", nil })
	ctx := context.Background()
	page, err := client.ImportsPage(ctx, "org-1", 0, 25)
	if err != nil || page.Total != 1 || page.Items[0].ID != "imp-1" {
		t.Fatalf("page=%#v err=%v", page, err)
	}
	record, err := client.Import(ctx, "org-1", "imp-1")
	if err != nil || record.Status != "ready-to-import" {
		t.Fatalf("record=%#v err=%v", record, err)
	}
	created, err := client.CreateImport(ctx, "org-1")
	if err != nil || created.ID != "imp-1" {
		t.Fatalf("created=%#v err=%v", created, err)
	}
	file := filepath.Join(t.TempDir(), "transactions.csv")
	if err := os.WriteFile(file, []byte("id,time\na,2026-01-01T00:00:00Z\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := client.UploadImportFile(ctx, created.FileUploadURL, file); err != nil {
		t.Fatal(err)
	}
	if uploadHadAuthorization {
		t.Fatal("signed upload leaked the Bitwave Authorization header")
	}
	if err := client.ValidateImport(ctx, "org-1", "imp-1"); err != nil {
		t.Fatal(err)
	}
	if err := client.RunImport(ctx, "org-1", "imp-1"); err != nil {
		t.Fatal(err)
	}
	rowErrors, err := client.ImportRowErrors(ctx, "org-1", "imp-1", "validate", 0, 100)
	if err != nil || len(rowErrors) != 1 || rowErrors[0].RowIndex == nil || *rowErrors[0].RowIndex != 2 {
		t.Fatalf("rowErrors=%#v err=%v", rowErrors, err)
	}
	status, preview, err := client.ImportPreview(ctx, "org-1", "imp-1")
	if err != nil || status != "preview-ready" || len(preview) != 1 {
		t.Fatalf("status=%s preview=%#v err=%v", status, preview, err)
	}
	if len(operations) < 7 {
		t.Fatalf("operations = %#v", operations)
	}
}

// The test server's listener is the Host header for its own request. Reusing it
// builds a signed-upload URL without closing over server before initialization.
func serverURLForRequest(r *http.Request) string {
	return "http://" + r.Host
}

func TestImportsPageDoesNotRetryOrFetchTheFullList(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body := readCommandBody(t, r)
		if r.URL.Path != "/v3/orgs/org-1/commands/cli-imports-page-query" || body["offset"] != float64(1) || body["limit"] != float64(5) {
			t.Errorf("request = %s %v", r.URL.Path, body)
		}
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	client := New(server.URL, func() (string, error) { return "token", nil })
	if _, err := client.ImportsPage(context.Background(), "org-1", 1, 5); err == nil || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestImportCommandChecksReceipt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"runImport":"wrong"}`))
	}))
	defer server.Close()
	client := New(server.URL, func() (string, error) { return "token", nil })
	if err := client.RunImport(context.Background(), "org-1", "imp-1"); err == nil {
		t.Fatal("expected mismatched receipt to fail")
	}
}
