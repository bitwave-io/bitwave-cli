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

// TransactionHistoryNotFoundDetail replaces the events endpoint's 404, which
// api-svc answers when the transaction has no recorded events. It is static so
// hosted adapters can publish it verbatim.
const TransactionHistoryNotFoundDetail = "no event history was found for this transaction; check that the ID is exactly as transaction search or get returned it"

// TransactionHistoryNotEventSourcedDetail replaces the events endpoint's 400
// not_es_enabled. It is static so hosted adapters can publish it verbatim, and
// it names the read that still works for such organizations.
const TransactionHistoryNotEventSourcedDetail = "transaction history is only available for organizations on event sourcing, and this organization is not; use transaction get --accounting-details for the saved categorization"

// TransactionEvents returns one page of a transaction's event stream, newest
// first, exactly as api-svc answers it ({"items":[...],"nextPageToken":"..."}).
// The page is passed through unchanged so every event's full data survives.
// A zero limit or empty pageToken is omitted so the server's default applies.
func (c *Client) TransactionEvents(ctx context.Context, orgID, transactionID string, limit int, pageToken string) (json.RawMessage, error) {
	query := url.Values{}
	if limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	if pageToken != "" {
		query.Set("pageToken", pageToken)
	}
	path := "/v3/orgs/" + url.PathEscape(orgID) + "/transactions/" + url.PathEscape(transactionID) + "/events"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	data, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, explainTransactionEventsRefusal(err)
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("transaction events response was not valid JSON")
	}
	return json.RawMessage(data), nil
}

// explainTransactionEventsRefusal gives the two refusals the events endpoint
// documents a static detail, keeping the status. The not-event-sourced check
// accepts both the documented {"error":"not_es_enabled"} envelope and api-svc's
// TxnErrorResponse ({"code":"not_es_enabled","message":"Not es org"}), whose
// code apierr does not surface. Every other error is returned unchanged.
func explainTransactionEventsRefusal(err error) error {
	var apiError *apierr.Error
	if !errors.As(err, &apiError) {
		return err
	}
	detail := strings.ToLower(apiError.Detail)
	switch {
	case apiError.Status == http.StatusNotFound:
		return &apierr.Error{Status: apiError.Status, Method: apiError.Method, URL: apiError.URL, Detail: TransactionHistoryNotFoundDetail}
	case apiError.Status == http.StatusBadRequest && (strings.Contains(detail, "not_es_enabled") || strings.Contains(detail, "not es org")):
		return &apierr.Error{Status: apiError.Status, Method: apiError.Method, URL: apiError.URL, Detail: TransactionHistoryNotEventSourcedDetail}
	default:
		return err
	}
}
