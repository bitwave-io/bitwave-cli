package orgreports

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/bitwave-io/bitwave-cli/internal/apierr"
)

type RuleCreateResult struct {
	Success bool            `json:"success"`
	Errors  json.RawMessage `json:"errors,omitempty"`
}

type RulesPage struct {
	Items         []json.RawMessage `json:"items"`
	NextPageToken string            `json:"nextPageToken,omitempty"`
}

func (c *Client) Rules(ctx context.Context, orgID string) ([]json.RawMessage, error) {
	var response struct {
		Rules []json.RawMessage `json:"rules"`
	}
	if err := c.postCommand(ctx, orgID, "cli-rules-query", map[string]any{}, &response); err != nil {
		return nil, err
	}
	return response.Rules, nil
}

func (c *Client) Rule(ctx context.Context, orgID, ruleID string) (json.RawMessage, error) {
	var response struct {
		Rule json.RawMessage `json:"rule"`
	}
	if err := c.postCommand(ctx, orgID, "cli-rule-query", map[string]any{"ruleId": ruleID}, &response); err != nil {
		return nil, err
	}
	if len(response.Rule) == 0 || string(response.Rule) == "null" {
		return nil, fmt.Errorf("rule %q was not found", ruleID)
	}
	return response.Rule, nil
}

func (c *Client) RulesPage(ctx context.Context, orgID string, pageLimit int, paginationToken string) (*RulesPage, error) {
	var response struct {
		Page RulesPage `json:"rulesPaginated"`
	}
	if err := c.postCommand(ctx, orgID, "cli-rules-page-query", map[string]any{"pageLimit": pageLimit, "paginationToken": paginationToken}, &response); err != nil {
		return nil, err
	}
	return &response.Page, nil
}

func (c *Client) CreateRule(ctx context.Context, orgID string, rule json.RawMessage) (*RuleCreateResult, error) {
	var response struct {
		CreateRule RuleCreateResult `json:"createRule"`
	}
	if err := c.postCommand(ctx, orgID, "cli-create-rule-mutation", map[string]any{"rule": rule}, &response); err != nil {
		return nil, err
	}
	if !response.CreateRule.Success {
		return &response.CreateRule, fmt.Errorf("create rule was rejected: %s", strings.TrimSpace(string(response.CreateRule.Errors)))
	}
	return &response.CreateRule, nil
}

func (c *Client) UpdateRule(ctx context.Context, orgID, ruleID string, rule json.RawMessage) (*RuleCreateResult, error) {
	var response struct {
		UpdateRule RuleCreateResult `json:"updateRule"`
	}
	if err := c.postCommand(ctx, orgID, "cli-update-rule-mutation", map[string]any{"ruleId": ruleID, "rule": rule}, &response); err != nil {
		return nil, err
	}
	if !response.UpdateRule.Success {
		return &response.UpdateRule, fmt.Errorf("update rule was rejected: %s", strings.TrimSpace(string(response.UpdateRule.Errors)))
	}
	return &response.UpdateRule, nil
}

// RulesRunStart is sync-coordinator's answer to invoking the organization's
// rules-workflow job: the run it started, not its outcome.
type RulesRunStart struct {
	JobRunID string `json:"jobRunId"`
	JobID    string `json:"jobId"`
	JobName  string `json:"jobName,omitempty"`
	Message  string `json:"message,omitempty"`
}

// RulesRunInvokePath is the sync-coordinator route that starts an
// organization's standard rules run: the api-svc-rules runner's
// rules-workflow job, whose id is deterministic ({orgId}.rules-workflow), so
// no job lookup is needed. It is the route the app's "Run rules" button uses.
// overrideHeartbeat=true cancels an in-flight run for the job and bypasses
// the heartbeat guard, so an explicit request starts a run even shortly
// after the last one finished (the web apps send the same).
func RulesRunInvokePath(orgID string) string {
	return "/v3/orgs/" + url.PathEscape(orgID) + "/jobs/api-svc-rules/rules-workflow/" + url.PathEscape(RulesRunJobID(orgID)) + "/invoke?overrideHeartbeat=true"
}

// RulesRunJobID is the sync-coordinator job id of an organization's standard
// rules run. It is deterministic, so a caller can read the job's runs without
// looking the job up.
func RulesRunJobID(orgID string) string {
	return orgID + ".rules-workflow"
}

// RulesRunRunsPath lists the newest runs of the organization's rules-workflow
// job (sync-coordinator GET /orgs/{orgId}/jobs/{jobId}/runs?limit=N).
func RulesRunRunsPath(orgID string, limit int) string {
	return "/v3/orgs/" + url.PathEscape(orgID) + "/jobs/" + url.PathEscape(RulesRunJobID(orgID)) + "/runs?limit=" + strconv.Itoa(limit)
}

// RulesRunGetPath reads one run of the organization's rules-workflow job
// (sync-coordinator GET /orgs/{orgId}/jobs/{jobId}/runs/{runId}).
func RulesRunGetPath(orgID, jobRunID string) string {
	return "/v3/orgs/" + url.PathEscape(orgID) + "/jobs/" + url.PathEscape(RulesRunJobID(orgID)) + "/runs/" + url.PathEscape(jobRunID)
}

// StartRulesRun asks sync-coordinator to start the organization's rules run
// and returns the job run it started. The run itself is asynchronous.
func (c *Client) StartRulesRun(ctx context.Context, orgID string) (*RulesRunStart, error) {
	var started RulesRunStart
	if err := c.doJSON(ctx, http.MethodPost, RulesRunInvokePath(orgID), map[string]any{}, &started); err != nil {
		return nil, err
	}
	if started.JobRunID == "" {
		return nil, fmt.Errorf("rules run response did not include a job run id")
	}
	return &started, nil
}

// BulkRulesNotEnabledDetail replaces the bulk-run endpoint's 403
// feature_not_enabled detail. It is static so hosted adapters can publish it
// verbatim, and it names the way out: the standard rules run needs no flag.
const BulkRulesNotEnabledDetail = "Bulk Run is not available because parallel rule processing is not enabled for this organization; use rule run (the standard rules run) instead"

func (c *Client) ExecuteBulkRules(ctx context.Context, orgID string, after, before int64) error {
	if after <= 0 || before <= 0 || after > before {
		return fmt.Errorf("invalid bulk rules date range: after=%d before=%d", after, before)
	}
	_, err := c.doEndpoint(ctx, http.MethodPost, c.BaseURL+"/org/"+url.PathEscape(orgID)+"/rules/execute", map[string]any{
		"executeUpdates": "true",
		"after":          after,
		"before":         before,
	}, true)
	return explainBulkRulesRefusal(err)
}

// explainBulkRulesRefusal turns the bulk-run endpoint's 403 for an
// organization without the parallel-rule-processing flag (api-svc answers
// code feature_not_enabled, message "Parallel rule processing is not enabled
// for this organization") into BulkRulesNotEnabledDetail. Every other error
// is returned unchanged.
func explainBulkRulesRefusal(err error) error {
	var apiError *apierr.Error
	if !errors.As(err, &apiError) || apiError.Status != http.StatusForbidden || !strings.Contains(strings.ToLower(apiError.Detail), "parallel rule processing") {
		return err
	}
	return &apierr.Error{Status: apiError.Status, Method: apiError.Method, URL: apiError.URL, Detail: BulkRulesNotEnabledDetail}
}

func (c *Client) ToggleRule(ctx context.Context, orgID, ruleID string, disabled bool) error {
	var response struct {
		Success bool `json:"toggleRuleStatus"`
	}
	if err := c.postCommand(ctx, orgID, "cli-toggle-rule-mutation", map[string]any{"ruleId": ruleID, "disabled": disabled}, &response); err != nil {
		return err
	}
	if !response.Success {
		return fmt.Errorf("toggle rule was rejected")
	}
	return nil
}

func (c *Client) DeleteRule(ctx context.Context, orgID, ruleID string) error {
	var response struct {
		Success bool `json:"deleteRule"`
	}
	if err := c.postCommand(ctx, orgID, "cli-delete-rule-mutation", map[string]any{"ruleId": ruleID}, &response); err != nil {
		return err
	}
	if !response.Success {
		return fmt.Errorf("delete rule was rejected")
	}
	return nil
}

func (c *Client) ValidateRule(ctx context.Context, orgID, transactionID, ruleID string) (json.RawMessage, error) {
	path := "/orgs/" + url.PathEscape(orgID) + "/transactions/" + url.PathEscape(transactionID) + "/rules/" + url.PathEscape(ruleID)
	data, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("rule validation response was not valid JSON")
	}
	return json.RawMessage(data), nil
}
