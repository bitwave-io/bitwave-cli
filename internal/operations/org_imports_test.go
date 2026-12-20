package operations

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitwave-io/bitwave-cli/internal/orgreports"
)

func TestImportCommandExposesManualImportLifecycle(t *testing.T) {
	cmd := testDefinition(newOrgImportsCmd())
	for _, path := range [][]string{
		{"template"}, {"list"}, {"status"}, {"preview"}, {"errors"},
		{"upload"}, {"validate"}, {"run"}, {"transactions"},
	} {
		found, _, err := cmd.Find(path)
		if err != nil || found == cmd {
			t.Errorf("missing command %q: %v", strings.Join(path, " "), err)
		}
	}
}

func TestImportTemplatePublishesAllSupportedColumns(t *testing.T) {
	cmd := testDefinition(newImportTemplateCmd())
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var result struct {
		SupportedColumns []string `json:"supportedColumns"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"blockchainId", "fee", "memo", "description", "fromAddress", "toAddress", "groupId"} {
		found := false
		for _, column := range result.SupportedColumns {
			if column == field {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("supported columns missing %q: %#v", field, result.SupportedColumns)
		}
	}
}

func TestImportTransactionsDryRunIsOneApprovalWorkflow(t *testing.T) {
	file := filepath.Join(t.TempDir(), "transactions.csv")
	if err := os.WriteFile(file, []byte("id,time,transactionType\na,2026-01-01T00:00:00Z,inflow\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := testDefinition(newImportTransactionsCmd())
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{file, "--org", "org-1", "--mode", "staged", "--dry-run", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var result mutationEnvelope
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Status != "preview" || result.Operation != "import-transactions" || result.Organization != "org-1" {
		t.Fatalf("result = %#v", result)
	}
	request, ok := result.Request.(map[string]any)
	if !ok || request["workflow"] != "manual-transaction-import" {
		t.Fatalf("request = %#v", result.Request)
	}
	steps, ok := request["steps"].([]any)
	if !ok || len(steps) != 4 {
		t.Fatalf("steps = %#v", request["steps"])
	}
	for index, command := range map[int]string{0: "cli-create-import-mutation", 2: "cli-validate-import-mutation", 3: "cli-run-import-mutation"} {
		step, _ := steps[index].(map[string]any)
		body, _ := step["body"].(map[string]any)
		if step["method"] != "POST" || step["path"] != "/v3/orgs/org-1/commands/"+command || body == nil || body["orgId"] != nil {
			t.Fatalf("step %d = %#v", index, step)
		}
		if index > 0 && body["id"] != "<importId>" {
			t.Fatalf("missing import id in step %d", index)
		}
	}
	if strings.Contains(out.String(), filepath.Dir(file)) {
		t.Fatalf("dry-run leaked absolute local path: %s", out.String())
	}
	if cmd.Flags().Lookup("no-wait") != nil {
		t.Fatal("combined workflow must stay attached; --no-wait would strand it before commit")
	}
}

func TestImportTransactionsRequiresConfirmation(t *testing.T) {
	file := filepath.Join(t.TempDir(), "transactions.csv")
	if err := os.WriteFile(file, []byte("id\na\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := testDefinition(newImportTransactionsCmd())
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{file, "--org", "org-1", "--mode", "staged"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "without --yes") {
		t.Fatalf("error = %v", err)
	}
}

func TestImportErrorsCSVUsesSpreadsheetRowsAndHumanMessages(t *testing.T) {
	index := 0
	index2 := 1
	data, err := importErrorsCSV([]orgreports.ImportRowError{
		{RowIndex: &index, Errors: []string{"Row 2: AccountID X does not exist", "bad ticker"}},
		{RowIndex: &index2, Errors: []string{"=HYPERLINK(\"bad\")"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "Row,Errors") || !strings.Contains(text, `2,AccountID X does not exist; bad ticker`) || !strings.Contains(text, `3,"'=HYPERLINK`) {
		t.Fatalf("csv = %q", text)
	}
}

func TestImportStatusClassification(t *testing.T) {
	zero := 0
	if !importValidationPassed(&orgreports.ImportRecord{Status: "ready-to-import", RowErrorCount: &orgreports.ImportRowErrorCount{Validate: zero}}) {
		t.Fatal("ready-to-import should pass validation")
	}
	if importValidationPassed(&orgreports.ImportRecord{Status: "validation-failed", RowErrorCount: &orgreports.ImportRowErrorCount{Validate: 2}}) {
		t.Fatal("validation-failed should not pass validation")
	}
	if !importRunDone(&orgreports.ImportRecord{Status: "completed-with-errors"}) {
		t.Fatal("completed-with-errors is terminal")
	}
	if importStable(&orgreports.ImportRecord{Status: "running"}) {
		t.Fatal("running is not stable")
	}
}

func TestImportRunResultDistinguishesIssuesAndWarnings(t *testing.T) {
	for _, test := range []struct {
		serverStatus string
		wantStatus   string
	}{
		{"completed-with-errors", "partial_success"},
		{"completed-with-warnings", "success_with_warnings"},
		{"completed", "success"},
	} {
		cmd := testDefinition(newImportRunCmd())
		var out bytes.Buffer
		cmd.SetOut(&out)
		if err := outputImportRunResult(businessTestCall(t, cmd), "run-transaction-import", true, "org-1", &orgreports.ImportRecord{ID: "imp-1", Status: test.serverStatus}); err != nil {
			t.Fatal(err)
		}
		var result mutationEnvelope
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Status != test.wantStatus {
			t.Errorf("server status %s emitted %s; want %s", test.serverStatus, result.Status, test.wantStatus)
		}
	}
}

func TestImportIndeterminateTellsAgentNotToRetry(t *testing.T) {
	cmd := testDefinition(newImportRunCmd())
	var out bytes.Buffer
	cmd.SetOut(&out)
	err := importIndeterminateError(businessTestCall(t, cmd), "run-transaction-import", true, "org-1", "imp-1", "run", contextDeadlineError{})
	if err == nil || !strings.Contains(err.Error(), "do not create a new import") {
		t.Fatalf("error = %v", err)
	}
	var result mutationEnvelope
	if jsonErr := json.Unmarshal(out.Bytes(), &result); jsonErr != nil {
		t.Fatal(jsonErr)
	}
	if result.Status != "indeterminate" || result.Error == nil || result.Error.Code != "import_status_unknown" {
		t.Fatalf("result = %#v", result)
	}
}

type contextDeadlineError struct{}

func (contextDeadlineError) Error() string { return "deadline exceeded" }

func TestImportTransactionsEndToEnd(t *testing.T) {
	file := filepath.Join(t.TempDir(), "transactions.csv")
	if err := os.WriteFile(file, []byte("id,time,transactionType\na,2026-01-01T00:00:00Z,inflow\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	uploaded, validated, ran := false, false, false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/upload" {
			if r.Header.Get("Authorization") != "" {
				t.Fatal("signed upload included Authorization")
			}
			uploaded = true
			return
		}
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer token" {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Path {
		case "/v3/orgs/org-1/commands/cli-create-import-mutation":
			_, _ = w.Write([]byte(`{"createImport":{"id":"imp-1","fileUploadUrl":"http://` + r.Host + `/upload?secret=hidden"}}`))
		case "/v3/orgs/org-1/commands/cli-validate-import-mutation":
			validated = true
			_, _ = w.Write([]byte(`{"validateImport":"imp-1"}`))
		case "/v3/orgs/org-1/commands/cli-run-import-mutation":
			ran = true
			_, _ = w.Write([]byte(`{"runImport":"imp-1"}`))
		case "/v3/orgs/org-1/commands/cli-import-status-query":
			status := "ready-to-import"
			if ran {
				status = "completed"
			}
			_, _ = w.Write([]byte(`{"getImport":{"id":"imp-1","status":"` + status + `","rowErrorCount":{"validate":0,"run":0}}}`))
		default:
			t.Fatalf("operation = %s", r.URL.Path)
		}
	}))
	defer server.Close()
	t.Setenv("BITWAVE_BASE_URL_CORE", server.URL)
	t.Setenv("BITWAVE_TOKEN", "token")

	cmd := testDefinition(newImportTransactionsCmd())
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{file, "--org", "org-1", "--mode", "staged", "--yes", "--json", "--poll-interval", "1ms", "--timeout", "1s"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v\n%s", err, out.String())
	}
	if !uploaded || !validated || !ran {
		t.Fatalf("uploaded=%t validated=%t ran=%t", uploaded, validated, ran)
	}
	var result mutationEnvelope
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Status != "success" {
		t.Fatalf("result = %#v", result)
	}
}

func TestImportTransactionsStopsOnValidationErrors(t *testing.T) {
	file := filepath.Join(t.TempDir(), "transactions.csv")
	if err := os.WriteFile(file, []byte("id\na\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/upload" {
			return
		}
		switch r.URL.Path {
		case "/v3/orgs/org-1/commands/cli-create-import-mutation":
			_, _ = w.Write([]byte(`{"createImport":{"id":"imp-bad","fileUploadUrl":"http://` + r.Host + `/upload"}}`))
		case "/v3/orgs/org-1/commands/cli-validate-import-mutation":
			_, _ = w.Write([]byte(`{"validateImport":"imp-bad"}`))
		case "/v3/orgs/org-1/commands/cli-import-status-query":
			_, _ = w.Write([]byte(`{"getImport":{"id":"imp-bad","status":"validation-failed","rowErrorCount":{"validate":2,"run":0}}}`))
		case "/v3/orgs/org-1/commands/cli-run-import-mutation":
			runCalled = true
		}
	}))
	defer server.Close()
	t.Setenv("BITWAVE_BASE_URL_CORE", server.URL)
	t.Setenv("BITWAVE_TOKEN", "token")
	cmd := testDefinition(newImportTransactionsCmd())
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{file, "--org", "org-1", "--mode", "staged", "--yes", "--json", "--poll-interval", "1ms", "--timeout", "1s"})
	err := cmd.Execute()
	if err == nil || runCalled {
		t.Fatalf("error=%v runCalled=%t", err, runCalled)
	}
	var result mutationEnvelope
	if jsonErr := json.Unmarshal(out.Bytes(), &result); jsonErr != nil {
		t.Fatal(jsonErr)
	}
	if result.Error == nil || result.Error.Code != "validation_failed" {
		t.Fatalf("result = %#v", result)
	}
}
