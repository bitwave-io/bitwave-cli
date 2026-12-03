package operations

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// userRemoveOperation is the catalogued `org admin users remove`, so these
// tests exercise the operation users run, not a copy of it.
func userRemoveOperation(t *testing.T) adminOperation {
	t.Helper()
	for _, operation := range adminOperations() {
		if operation.Name == "user-remove" {
			return operation
		}
	}
	t.Fatal("user-remove is not in the admin catalog")
	return adminOperation{}
}

// userRemoveServer answers POST /graphql with status and body, and records
// each request body it was sent.
func userRemoveServer(t *testing.T, status int, body string) *[]map[string]any {
	t.Helper()
	var sent []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/graphql" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Errorf("request lost its token: %q", r.Header.Get("Authorization"))
		}
		raw, _ := io.ReadAll(r.Body)
		var request map[string]any
		if err := json.Unmarshal(raw, &request); err != nil {
			t.Errorf("decode request: %v", err)
		}
		sent = append(sent, request)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	t.Setenv("BITWAVE_BASE_URL_CORE", server.URL)
	t.Setenv("BITWAVE_TOKEN", "token")
	return &sent
}

// runUserRemove runs `users remove principal-1 --org org-1` plus extra flags.
// Stdout and stderr are kept apart: stdout must hold exactly one envelope.
func runUserRemove(t *testing.T, extra ...string) (map[string]any, string, error) {
	t.Helper()
	cmd := testDefinition(newAdminOperationCmd(userRemoveOperation(t)))
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(append([]string{"principal-1", "--org", "org-1"}, extra...))
	err := cmd.Execute()
	var envelope map[string]any
	if stdout.Len() > 0 {
		decoder := json.NewDecoder(&stdout)
		if jsonErr := decoder.Decode(&envelope); jsonErr != nil {
			t.Fatalf("stdout is not a JSON envelope: %v", jsonErr)
		}
		if decoder.More() {
			t.Fatalf("stdout holds more than one JSON value")
		}
	}
	return envelope, stderr.String(), err
}

func decodeJSON(t *testing.T, text string) any {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		t.Fatalf("bad fixture %s: %v", text, err)
	}
	return value
}

func TestAdminUserRemoveConfirmedKeepsTheSuccessEnvelope(t *testing.T) {
	body := `{"data":{"removeOrgUser":{"success":true,"errors":[]}}}`
	sent := userRemoveServer(t, http.StatusOK, body)

	envelope, _, err := runUserRemove(t, "--yes")
	if err != nil {
		t.Fatalf("confirmed removal returned an error: %v", err)
	}
	want := map[string]any{
		"schemaVersion": "1", "status": "success", "organization": "org-1",
		"area": "users", "operation": "user-remove", "statusCode": float64(200),
		"result": decodeJSON(t, body),
	}
	if !reflect.DeepEqual(envelope, want) {
		t.Fatalf("envelope = %#v\nwant %#v", envelope, want)
	}
	if len(*sent) != 1 {
		t.Fatalf("sent %d requests, want 1", len(*sent))
	}
	variables := (*sent)[0]["variables"].(map[string]any)
	if variables["orgId"] != "org-1" || variables["userId"] != "principal-1" {
		t.Fatalf("variables = %#v", variables)
	}
}

func TestAdminUserRemoveUnconfirmedResultsAreIndeterminate(t *testing.T) {
	cases := map[string]string{
		// What api-svc answered on 2026-12-03 for a removal that had gone through.
		"null success and errors":   `{"data":{"removeOrgUser":{"success":null,"errors":null}}}`,
		"null success with errors":  `{"data":{"removeOrgUser":{"success":null,"errors":["Problem removing user"]}}}`,
		"success missing":           `{"data":{"removeOrgUser":{"errors":[]}}}`,
		"success not a boolean":     `{"data":{"removeOrgUser":{"success":"true","errors":[]}}}`,
		"success true with errors":  `{"data":{"removeOrgUser":{"success":true,"errors":["but also this"]}}}`,
		"null result":               `{"data":{"removeOrgUser":null}}`,
		"result not an object":      `{"data":{"removeOrgUser":"ok"}}`,
		"field missing":             `{"data":{}}`,
		"null data":                 `{"data":null}`,
		"body is not a JSON object": `[]`,
		"body is not JSON":          `removed`,
		"empty body":                ``,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			sent := userRemoveServer(t, http.StatusOK, body)

			envelope, _, err := runUserRemove(t, "--yes")
			if err == nil {
				t.Fatal("an unconfirmed removal exited zero")
			}
			const message = "Bitwave did not confirm the operation. Read the organization membership before retrying."
			if !strings.Contains(err.Error(), message) {
				t.Fatalf("error = %v", err)
			}
			if envelope["status"] != "indeterminate" {
				t.Fatalf("status = %v, want indeterminate", envelope["status"])
			}
			wantError := map[string]any{"code": "ORG_USER_REMOVE_RESULT_UNCONFIRMED", "message": message}
			if !reflect.DeepEqual(envelope["error"], wantError) {
				t.Fatalf("error = %#v", envelope["error"])
			}
			for field, value := range map[string]any{
				"schemaVersion": "1", "organization": "org-1", "area": "users",
				"operation": "user-remove", "statusCode": float64(200),
			} {
				if envelope[field] != value {
					t.Fatalf("%s = %v, want %v", field, envelope[field], value)
				}
			}
			// The backend's own answer stays in the envelope, as decoded JSON when it is JSON.
			var wantResult any
			if trimmed := strings.TrimSpace(body); trimmed != "" {
				if json.Unmarshal([]byte(trimmed), &wantResult) != nil {
					wantResult = body
				}
			}
			if !reflect.DeepEqual(envelope["result"], wantResult) {
				t.Fatalf("result = %#v, want %#v", envelope["result"], wantResult)
			}
			if len(*sent) != 1 {
				t.Fatalf("sent %d requests, want exactly 1 (no retry)", len(*sent))
			}
		})
	}
}

func TestAdminUserRemoveExplicitFalseIsARejection(t *testing.T) {
	long := strings.Repeat("x", 400)
	cases := map[string]struct{ body, message string }{
		"with a reason": {
			`{"data":{"removeOrgUser":{"success":false,"errors":["User not found in the org"]}}}`,
			"Bitwave rejected the operation: User not found in the org",
		},
		"first usable reason, whitespace collapsed": {
			`{"data":{"removeOrgUser":{"success":false,"errors":[null,"  ","Missing\n  scope","second"]}}}`,
			"Bitwave rejected the operation: Missing scope",
		},
		"reason truncated": {
			`{"data":{"removeOrgUser":{"success":false,"errors":["` + long + `"]}}}`,
			"Bitwave rejected the operation: " + strings.Repeat("x", 300) + "…",
		},
		"reason truncated on a character boundary": {
			`{"data":{"removeOrgUser":{"success":false,"errors":["` + strings.Repeat("é", 400) + `"]}}}`,
			"Bitwave rejected the operation: " + strings.Repeat("é", 300) + "…",
		},
		"null errors":  {`{"data":{"removeOrgUser":{"success":false,"errors":null}}}`, "Bitwave rejected the operation."},
		"empty errors": {`{"data":{"removeOrgUser":{"success":false,"errors":[]}}}`, "Bitwave rejected the operation."},
		"no errors":    {`{"data":{"removeOrgUser":{"success":false}}}`, "Bitwave rejected the operation."},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			sent := userRemoveServer(t, http.StatusOK, tc.body)

			envelope, _, err := runUserRemove(t, "--yes")
			if err == nil {
				t.Fatal("a rejected removal exited zero")
			}
			if !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.message)
			}
			if envelope["status"] != "failed" {
				t.Fatalf("status = %v, want failed", envelope["status"])
			}
			wantError := map[string]any{"code": "ORG_USER_REMOVE_REJECTED", "message": tc.message}
			if !reflect.DeepEqual(envelope["error"], wantError) {
				t.Fatalf("error = %#v, want %#v", envelope["error"], wantError)
			}
			if !reflect.DeepEqual(envelope["result"], decodeJSON(t, tc.body)) {
				t.Fatalf("result = %#v", envelope["result"])
			}
			if len(*sent) != 1 {
				t.Fatalf("sent %d requests, want 1", len(*sent))
			}
		})
	}
}

func TestAdminUserRemoveWritesTheVerdictToTheOutFileAndStillFails(t *testing.T) {
	userRemoveServer(t, http.StatusOK, `{"data":{"removeOrgUser":{"success":null,"errors":null}}}`)
	out := filepath.Join(t.TempDir(), "result.json")

	envelope, _, err := runUserRemove(t, "--yes", "--out", out)
	if err == nil {
		t.Fatal("an unconfirmed removal exited zero")
	}
	if envelope != nil {
		t.Fatalf("stdout got an envelope although --out was given: %#v", envelope)
	}
	data, readErr := os.ReadFile(out)
	if readErr != nil {
		t.Fatal(readErr)
	}
	var saved map[string]any
	if jsonErr := json.Unmarshal(data, &saved); jsonErr != nil {
		t.Fatalf("out file is not JSON: %v\n%s", jsonErr, data)
	}
	if saved["status"] != "indeterminate" || saved["error"].(map[string]any)["code"] != "ORG_USER_REMOVE_RESULT_UNCONFIRMED" {
		t.Fatalf("saved envelope = %#v", saved)
	}
}

func TestAdminUserRemoveKeepsTopLevelAndHTTPErrorHandling(t *testing.T) {
	t.Run("top-level GraphQL errors", func(t *testing.T) {
		userRemoveServer(t, http.StatusOK, `{"data":{"removeOrgUser":null},"errors":[{"message":"User not in org"}]}`)

		envelope, _, err := runUserRemove(t, "--yes")
		if err == nil || !strings.Contains(err.Error(), "User not in org") {
			t.Fatalf("error = %v", err)
		}
		if envelope != nil {
			t.Fatalf("a top-level GraphQL error wrote an envelope: %#v", envelope)
		}
	})
	t.Run("HTTP 403", func(t *testing.T) {
		userRemoveServer(t, http.StatusForbidden, `{"message":"forbidden"}`)

		envelope, _, err := runUserRemove(t, "--yes")
		if err == nil || !strings.Contains(err.Error(), "403") {
			t.Fatalf("error = %v", err)
		}
		if envelope != nil {
			t.Fatalf("an HTTP error wrote an envelope: %#v", envelope)
		}
	})
}

func TestAdminUserRemoveDryRunAndMissingYesSendNothing(t *testing.T) {
	sent := userRemoveServer(t, http.StatusOK, `{"data":{"removeOrgUser":{"success":true,"errors":[]}}}`)

	envelope, _, err := runUserRemove(t, "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if envelope["status"] != "preview" || envelope["submitted"] != false {
		t.Fatalf("preview envelope = %#v", envelope)
	}
	if _, _, err := runUserRemove(t); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("expected a --yes error, got %v", err)
	}
	if len(*sent) != 0 {
		t.Fatalf("sent %d requests, want none", len(*sent))
	}
}

// Other GraphQL admin mutations answer with their own shapes, so the OpResult
// check must stay off unless an operation opts in.
func TestAdminOpResultCheckIsOnlyOnUserRemove(t *testing.T) {
	for _, operation := range adminOperations() {
		if (operation.OpResult.Field != "") != (operation.Name == "user-remove") {
			t.Errorf("%s: OpResult = %#v", operation.Name, operation.OpResult)
		}
	}
	userRemoveServer(t, http.StatusOK, `{"data":{"declineInvitation":true}}`)
	operation := adminGraphQLOperation("users", "invitation-cancel", "cancel-invitation INVITATION_ID", "test", gqlCancelInvitation, "inviteId")
	cmd := testDefinition(newAdminOperationCmd(operation))
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"invite-1", "--org", "org-1", "--yes"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("an operation without an OpResult check failed: %v", err)
	}
	if !strings.Contains(stdout.String(), `"status": "success"`) {
		t.Fatalf("stdout = %s", stdout.String())
	}
}
