package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const transactionHistoryPage = `{"items":[{"version":12,"type":"TxnCategorized","timestamp":"2026-11-03T17:20:00.000Z","actorPrincipalId":"user-1","actorName":"Jane Doe","summary":"Categorized transaction","data":{"categorizationMethod":"rule","categorizeByRuleId":"rule-1","categorization":{"type":"trade"}}},{"version":11,"type":"TxnCreated","timestamp":"2026-11-01T09:00:00.000Z","summary":"Created transaction","data":{"type":"TxnCreated"}}],"nextPageToken":"11"}`

// The history of a transaction whose id contains "/" is read from one escaped
// path segment, and the server's page (items with their full data, plus
// nextPageToken) reaches the caller unchanged through both adapters.
func TestTransactionHistoryPassesThePageThroughBothAdapters(t *testing.T) {
	for _, test := range []struct {
		name  string
		args  map[string]any
		argv  []string
		query map[string]string
	}{
		{name: "default page", args: map[string]any{}, query: map[string]string{"limit": "20"}},
		{name: "next page", args: map[string]any{"limit": 50, "page-token": "12"}, argv: []string{"--limit", "50", "--page-token", "12"}, query: map[string]string{"limit": "50", "pageToken": "12"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			const transactionID = "import/batch-1:row-42"
			calls := 0
			options := Options{OrganizationID: "org-1", Token: "test-token", CoreBaseURL: "https://unit.invalid", HTTPClient: &http.Client{Transport: contractTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != http.MethodGet || r.URL.EscapedPath() != "/v3/orgs/org-1/transactions/import%2Fbatch-1:row-42/events" {
					t.Fatalf("request = %s %s, want the id as one escaped segment", r.Method, r.URL.EscapedPath())
				}
				got := map[string]string{}
				for name, values := range r.URL.Query() {
					got[name] = strings.Join(values, ",")
				}
				if !reflect.DeepEqual(got, test.query) {
					t.Fatalf("query = %v, want %v", got, test.query)
				}
				return contractResponse(r, transactionHistoryPage), nil
			})}}
			args := map[string]any{"arguments": []string{transactionID}}
			for name, value := range test.args {
				args[name] = value
			}
			typed, err := NewClient(options).Invoke(context.Background(), Request{Operation: "bitwave_transaction_history", Arguments: contractJSON(t, args)})
			if err != nil {
				t.Fatal(err)
			}
			argv := ExecuteWithOptions(context.Background(), ExecuteOptions{ClientOptions: options, Args: append([]string{"transaction", "history", transactionID}, test.argv...)})
			if argv.Err != nil || argv.ExitCode != 0 {
				t.Fatalf("CLI failed: %+v", argv)
			}
			var want any
			if err := json.Unmarshal([]byte(transactionHistoryPage), &want); err != nil {
				t.Fatal(err)
			}
			for adapter, output := range map[string]string{"typed": typed.Output, "argv": argv.Stdout} {
				var got any
				if err := json.Unmarshal([]byte(output), &got); err != nil {
					t.Fatalf("%s output is not JSON: %q", adapter, output)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("%s output = %s, want the server page unchanged", adapter, output)
				}
			}
			if calls != 2 {
				t.Fatalf("HTTP calls = %d, want 2", calls)
			}
		})
	}
}

// Refusals keep their HTTP status, and the two the endpoint documents (no
// events, organization not on event sourcing) carry static, publishable
// details.
func TestTransactionHistorySurfacesRefusals(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
		detail string
	}{
		{"no events", http.StatusNotFound, `{"error":"not_found"}`, TransactionHistoryNotFoundDetail},
		{"not event sourced", http.StatusBadRequest, `{"error":"not_es_enabled","message":"Not es org"}`, TransactionHistoryNotEventSourcedDetail},
	} {
		t.Run(test.name, func(t *testing.T) {
			options := Options{OrganizationID: "org-1", Token: "test-token", CoreBaseURL: "https://unit.invalid", HTTPClient: &http.Client{Transport: contractTransport(func(r *http.Request) (*http.Response, error) {
				response := contractResponse(r, test.body)
				response.StatusCode = test.status
				response.Body = io.NopCloser(strings.NewReader(test.body))
				return response, nil
			})}}
			_, typed := NewClient(options).Invoke(context.Background(), Request{Operation: "bitwave_transaction_history", Arguments: json.RawMessage(`{"arguments":["txn-1"]}`)})
			argv := ExecuteWithOptions(context.Background(), ExecuteOptions{ClientOptions: options, Args: []string{"transaction", "history", "txn-1"}})
			for adapter, err := range map[string]error{"typed": typed, "argv": argv.Err} {
				var apiError *APIError
				if !errors.As(err, &apiError) || apiError.Status != test.status || apiError.Detail != test.detail {
					t.Fatalf("%s err = %v, want status %d detail %q", adapter, err, test.status, test.detail)
				}
			}
			if argv.ExitCode == 0 || !strings.Contains(argv.Stderr, test.detail) {
				t.Fatalf("terminal diagnostics: %+v", argv)
			}
		})
	}
}
