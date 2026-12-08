package operations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	op "github.com/bitwave-io/bitwave-cli/internal/operation"
)

// recordingPlatform is a concrete fake of the gateway: it records every
// request (method, path with query, and body) and answers each with the body
// its answer function returns, or 200 {} when answer is nil.
type recordingPlatform struct {
	mu       sync.Mutex
	requests []platformRequest
	answer   func(r *http.Request) (int, string)
}

type platformRequest struct {
	Method string
	Path   string
	Body   string
}

func (p *recordingPlatform) runtime(t *testing.T) *op.Runtime {
	t.Helper()
	runtime, err := op.NewRuntime(op.Options{
		WorkingDirectory: t.TempDir(), OrganizationID: "org-1", Token: "token", CoreBaseURL: "https://unit.invalid",
		HTTPClient: &http.Client{Transport: businessTransport(func(r *http.Request) (*http.Response, error) {
			var body []byte
			if r.Body != nil {
				body, _ = io.ReadAll(r.Body)
			}
			p.mu.Lock()
			p.requests = append(p.requests, platformRequest{Method: r.Method, Path: r.URL.RequestURI(), Body: string(body)})
			p.mu.Unlock()
			status, response := http.StatusOK, `{}`
			if p.answer != nil {
				status, response = p.answer(r)
			}
			return jsonResponse(r, status, response), nil
		})},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	return runtime
}

func (p *recordingPlatform) only(t *testing.T) platformRequest {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.requests) != 1 {
		t.Fatalf("requests = %#v, want exactly one", p.requests)
	}
	return p.requests[0]
}

func runDefinition(t *testing.T, runtime *op.Runtime, definition *op.Definition, args, flags []string) (string, error) {
	t.Helper()
	var output bytes.Buffer
	call := op.NewCall(op.WithRuntime(context.Background(), runtime), definition, nil, &output, io.Discard)
	if err := definition.Flags().Parse(flags); err != nil {
		t.Fatal(err)
	}
	err := definition.Invoke(call, args)
	return output.String(), err
}

func adminOperationNamed(t *testing.T, name string) adminOperation {
	t.Helper()
	for _, operation := range adminOperations() {
		if operation.Name == name {
			return operation
		}
	}
	t.Fatalf("admin operation %q not found", name)
	return adminOperation{}
}

func graphQLRequestBody(t *testing.T, raw string) (string, map[string]any) {
	t.Helper()
	var body struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatalf("decode GraphQL body %q: %v", raw, err)
	}
	return body.Query, body.Variables
}

// close invocation get must reach actions-svc through the only gateway route
// that serves invocations: /v3/orgs/{org}/actions/invocations/{id}.
func TestCloseInvocationGetUsesTheGatewayActionsInvocationRoute(t *testing.T) {
	var get *op.Definition
	for _, child := range newCloseInvocationCmd().Commands() {
		if strings.HasPrefix(child.Use, "get ") {
			get = child
		}
	}
	if get == nil {
		t.Fatal("close invocation get not found")
	}
	platform := &recordingPlatform{answer: func(*http.Request) (int, string) { return http.StatusOK, `{"id":"inv/1","status":"completed"}` }}
	output, err := runDefinition(t, platform.runtime(t), get, []string{"inv/1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	request := platform.only(t)
	if request.Method != http.MethodGet || request.Path != "/v3/orgs/org-1/actions/invocations/inv%2F1" {
		t.Fatalf("request = %s %s, want GET /v3/orgs/org-1/actions/invocations/inv%%2F1", request.Method, request.Path)
	}
	if !strings.Contains(output, `"status":"completed"`) {
		t.Fatalf("output = %q", output)
	}
}

// users cancel-invitation must revoke the invitation as an admin of the
// organization (org-scoped revokeInvitation), not send the invitee's
// declineInvitation, which reports success even when nothing was revoked.
func TestUsersCancelInvitationSendsOrgScopedRevokeInvitation(t *testing.T) {
	platform := &recordingPlatform{answer: func(*http.Request) (int, string) {
		return http.StatusOK, `{"data":{"revokeInvitation":true}}`
	}}
	definition := newAdminOperationCmd(adminOperationNamed(t, "invitation-cancel"))
	if _, err := runDefinition(t, platform.runtime(t), definition, []string{"invite-9"}, []string{"--yes"}); err != nil {
		t.Fatal(err)
	}
	query, variables := graphQLRequestBody(t, platform.only(t).Body)
	if !strings.Contains(query, "revokeInvitation(orgId: $orgId, inviteId: $inviteId)") || strings.Contains(query, "declineInvitation") {
		t.Fatalf("query = %s", query)
	}
	if variables["orgId"] != "org-1" || variables["inviteId"] != "invite-9" {
		t.Fatalf("variables = %#v", variables)
	}
}

// A refused revoke (another org's invitation, or no users:create) is a
// GraphQL error and must surface as a failure, never as success.
func TestUsersCancelInvitationSurfacesARefusal(t *testing.T) {
	platform := &recordingPlatform{answer: func(*http.Request) (int, string) {
		return http.StatusOK, `{"data":null,"errors":[{"message":"Invite not found"}]}`
	}}
	definition := newAdminOperationCmd(adminOperationNamed(t, "invitation-cancel"))
	_, err := runDefinition(t, platform.runtime(t), definition, []string{"invite-9"}, []string{"--yes"})
	if err == nil || !strings.Contains(err.Error(), "Invite not found") {
		t.Fatalf("err = %v, want the server's refusal", err)
	}
}

func TestSystemJobRetryAndResumeSendTheirMutations(t *testing.T) {
	cases := []struct {
		name, field, answer string
	}{
		{"system-job-retry", "retrySystemJob(orgId: $orgId, jobRunId: $jobRunId)", `{"data":{"retrySystemJob":"run-2"}}`},
		{"system-job-resume", "resumeSystemJob(orgId: $orgId, jobRunId: $jobRunId) { jobRunId status }", `{"data":{"resumeSystemJob":{"jobRunId":"run-1","status":"resumed"}}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			platform := &recordingPlatform{answer: func(*http.Request) (int, string) { return http.StatusOK, tc.answer }}
			definition := newAdminOperationCmd(adminOperationNamed(t, tc.name))
			output, err := runDefinition(t, platform.runtime(t), definition, []string{"run-1"}, []string{"--yes"})
			if err != nil {
				t.Fatal(err)
			}
			query, variables := graphQLRequestBody(t, platform.only(t).Body)
			if !strings.HasPrefix(strings.TrimSpace(query), "mutation") || !strings.Contains(query, tc.field) {
				t.Fatalf("query = %s", query)
			}
			if variables["orgId"] != "org-1" || variables["jobRunId"] != "run-1" {
				t.Fatalf("variables = %#v", variables)
			}
			if !strings.Contains(output, "run-") {
				t.Fatalf("output = %q", output)
			}
		})
	}
}

// Retry and resume change the organization: without --yes or --dry-run they
// refuse locally and send nothing.
func TestSystemJobRetryAndResumeRequireConfirmation(t *testing.T) {
	for _, name := range []string{"system-job-retry", "system-job-resume"} {
		platform := &recordingPlatform{}
		definition := newAdminOperationCmd(adminOperationNamed(t, name))
		_, err := runDefinition(t, platform.runtime(t), definition, []string{"run-1"}, nil)
		var confirmation *op.ConfirmationRequiredError
		if !errors.As(err, &confirmation) && (err == nil || !strings.Contains(err.Error(), "--yes")) {
			t.Fatalf("%s: err = %v, want a confirmation refusal", name, err)
		}
		if len(platform.requests) != 0 {
			t.Fatalf("%s sent %d request(s) without confirmation", name, len(platform.requests))
		}
	}
}

func TestSyncJobReadsUseSyncCoordinatorRoutes(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		flags []string
		path  string
	}{
		{"sync-jobs-list", nil, []string{"--query", "walletId=w 1", "--query", "jobType=sync"}, "/v3/orgs/org-1/jobs?jobType=sync&walletId=w+1"},
		{"sync-job-runs", []string{"org-1.rules-workflow"}, []string{"--query", "limit=3"}, "/v3/orgs/org-1/jobs/org-1.rules-workflow/runs?limit=3"},
		{"sync-job-run-get", []string{"job/1", "run-7"}, nil, "/v3/orgs/org-1/jobs/job%2F1/runs/run-7"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			platform := &recordingPlatform{answer: func(*http.Request) (int, string) { return http.StatusOK, `{"runs":[]}` }}
			definition := newAdminOperationCmd(adminOperationNamed(t, tc.name))
			if _, err := runDefinition(t, platform.runtime(t), definition, tc.args, tc.flags); err != nil {
				t.Fatal(err)
			}
			request := platform.only(t)
			if request.Method != http.MethodGet || request.Path != tc.path {
				t.Fatalf("request = %s %s, want GET %s", request.Method, request.Path, tc.path)
			}
		})
	}
}

func TestRulesRunStatusListsTheNewestRulesWorkflowRuns(t *testing.T) {
	platform := &recordingPlatform{answer: func(*http.Request) (int, string) {
		return http.StatusOK, `{"runs":[{"jobRunId":"run-2","status":"running"}]}`
	}}
	output, err := runDefinition(t, platform.runtime(t), newRulesRunStatusCmd(), nil, []string{"--limit", "2"})
	if err != nil {
		t.Fatal(err)
	}
	if request := platform.only(t); request.Method != http.MethodGet || request.Path != "/v3/orgs/org-1/jobs/org-1.rules-workflow/runs?limit=2" {
		t.Fatalf("request = %s %s", request.Method, request.Path)
	}
	if !strings.Contains(output, `"run-2"`) {
		t.Fatalf("output = %q", output)
	}
}

func TestRulesRunStatusReadsOneRun(t *testing.T) {
	platform := &recordingPlatform{answer: func(*http.Request) (int, string) {
		return http.StatusOK, `{"run":{"jobRunId":"run 2","status":"failed","statusMessage":"boom"}}`
	}}
	output, err := runDefinition(t, platform.runtime(t), newRulesRunStatusCmd(), []string{"run 2"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if request := platform.only(t); request.Path != "/v3/orgs/org-1/jobs/org-1.rules-workflow/runs/run%202" {
		t.Fatalf("path = %s", request.Path)
	}
	if !strings.Contains(output, `"failed"`) {
		t.Fatalf("output = %q", output)
	}
}

// A failed read is an error, never an empty result.
func TestRulesRunStatusSurfacesAFailedRead(t *testing.T) {
	platform := &recordingPlatform{answer: func(*http.Request) (int, string) { return http.StatusNotFound, `{"message":"job run not found"}` }}
	_, err := runDefinition(t, platform.runtime(t), newRulesRunStatusCmd(), []string{"run-x"}, nil)
	if err == nil || !strings.Contains(err.Error(), "rules run status") {
		t.Fatalf("err = %v", err)
	}
}

func TestRulesRunStatusRefusesAnOutOfRangeLimitWithoutARequest(t *testing.T) {
	for _, limit := range []string{"0", "51"} {
		platform := &recordingPlatform{}
		_, err := runDefinition(t, platform.runtime(t), newRulesRunStatusCmd(), nil, []string{"--limit", limit})
		var validation *op.ValidationError
		if !errors.As(err, &validation) {
			t.Fatalf("limit %s: err = %v, want a validation error", limit, err)
		}
		if len(platform.requests) != 0 {
			t.Fatalf("limit %s sent a request", limit)
		}
	}
}

// rule run tells the caller how to read the run it started.
func TestRuleRunPointsAtRunStatus(t *testing.T) {
	platform := &recordingPlatform{answer: func(*http.Request) (int, string) {
		return http.StatusOK, `{"jobRunId":"run-5","jobId":"org-1.rules-workflow"}`
	}}
	output, err := runDefinition(t, platform.runtime(t), newRunRulesCmd(), nil, []string{"--yes", "--json=false"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "rule run-status run-5") {
		t.Fatalf("output = %q", output)
	}
}

// The GraphQL cache-clear op sent clearPriceCache, which no backend serves;
// it is gone, and no pricing operation may send that mutation again.
func TestNoPricingOperationSendsTheUnservedClearPriceCacheMutation(t *testing.T) {
	for _, operation := range pricingOperations() {
		if strings.Contains(operation.Name, "graphql") && strings.Contains(operation.Name, "cache") {
			t.Fatalf("operation %q is back", operation.Name)
		}
	}
	for _, definition := range []*op.Definition{newOrgPricingCmd()} {
		var walk func(*op.Definition)
		walk = func(d *op.Definition) {
			if strings.Contains(d.Use, "cache-clear-graphql") {
				t.Fatalf("command %q is back", d.Use)
			}
			for _, child := range d.Commands() {
				walk(child)
			}
		}
		walk(definition)
	}
}
