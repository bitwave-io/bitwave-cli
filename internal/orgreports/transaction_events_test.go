package orgreports

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bitwave-io/bitwave-cli/internal/apierr"
)

const transactionEventsPage = `{"items":[{"version":12,"type":"TxnCategorized","timestamp":"2026-11-03T17:20:00.000Z","actorPrincipalId":"user-1","actorName":"Jane Doe","summary":"Categorized transaction","data":{"categorizationMethod":"rule","categorizeByRuleId":"rule-1","futureField":{"kept":true}}}],"nextPageToken":"12"}`

// Transaction ids may contain "/" (imported rows); the id must travel as one
// escaped path segment, and paging parameters as query parameters.
func TestTransactionEventsEscapesTheIDAndSendsPaging(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer token" {
			t.Fatalf("request = %s auth=%q", r.Method, r.Header.Get("Authorization"))
		}
		if want := "/v3/orgs/org%201/transactions/import%2Fbatch-1:row%2042/events"; r.URL.EscapedPath() != want || !strings.HasPrefix(r.RequestURI, want+"?") {
			t.Fatalf("path = %s (request URI %s), want %s", r.URL.EscapedPath(), r.RequestURI, want)
		}
		query := r.URL.Query()
		if query.Get("limit") != "50" || query.Get("pageToken") != "12" || len(query) != 2 {
			t.Fatalf("query = %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(transactionEventsPage))
	}))
	defer server.Close()

	client := New(server.URL, func() (string, error) { return "token", nil })
	page, err := client.TransactionEvents(context.Background(), "org 1", "import/batch-1:row 42", 50, "12")
	if err != nil {
		t.Fatal(err)
	}
	if string(page) != transactionEventsPage {
		t.Fatalf("page was not passed through unchanged: %s", page)
	}
}

// With no limit and no page token the server's own defaults apply.
func TestTransactionEventsOmitsUnsetPaging(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/v3/orgs/org-1/transactions/ETH.0xabc/events" || r.URL.RawQuery != "" {
			t.Fatalf("request = %s", r.URL)
		}
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer server.Close()

	client := New(server.URL, func() (string, error) { return "token", nil })
	page, err := client.TransactionEvents(context.Background(), "org-1", "ETH.0xabc", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if string(page) != `{"items":[]}` {
		t.Fatalf("page = %s", page)
	}
}

func TestTransactionEventsRejectsANonJSONAnswer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html>not json</html>`))
	}))
	defer server.Close()

	client := New(server.URL, func() (string, error) { return "token", nil })
	if _, err := client.TransactionEvents(context.Background(), "org-1", "txn-1", 20, ""); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("err = %v, want an invalid JSON error", err)
	}
}

// api-svc answers 404 when the transaction has no events and 400
// not_es_enabled for organizations not on event sourcing. Both keep their
// status and get a static detail that says what happened; any other refusal
// keeps the server's words.
func TestTransactionEventsExplainsRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		detail string
	}{
		{"no events", http.StatusNotFound, `{"error":"not_found","message":"No events for transaction"}`, TransactionHistoryNotFoundDetail},
		{"no events, empty body", http.StatusNotFound, ``, TransactionHistoryNotFoundDetail},
		{"not event sourced, contract envelope", http.StatusBadRequest, `{"error":"not_es_enabled"}`, TransactionHistoryNotEventSourcedDetail},
		{"not event sourced, TxnErrorResponse envelope", http.StatusBadRequest, `{"code":"not_es_enabled","message":"Not es org"}`, TransactionHistoryNotEventSourcedDetail},
		{"other bad request", http.StatusBadRequest, `{"error":"invalid_page_token","message":"pageToken must be a positive integer"}`, "pageToken must be a positive integer"},
		{"forbidden", http.StatusForbidden, `{"message":"User lacks transactions:read"}`, "User lacks transactions:read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			client := New(server.URL, func() (string, error) { return "token", nil })
			_, err := client.TransactionEvents(context.Background(), "org-1", "txn-1", 20, "")
			var apiError *apierr.Error
			if !errors.As(err, &apiError) {
				t.Fatalf("err = %v, want an API error", err)
			}
			if apiError.Status != tc.status || apiError.Detail != tc.detail {
				t.Fatalf("err = %#v, want status %d detail %q", apiError, tc.status, tc.detail)
			}
		})
	}
}
