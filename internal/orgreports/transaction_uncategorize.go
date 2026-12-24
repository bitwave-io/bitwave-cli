package orgreports

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/bitwave-io/bitwave-cli/internal/apierr"
)

// UncategorizeTransactionsMutation is the mutation the Transactions page
// sends for its selected rows.
const UncategorizeTransactionsMutation = `mutation UncategorizeTransactions($orgId: ID!, $transactionIds: [ID!]!) { uncategorizeTransactions(orgId: $orgId, transactionIds: $transactionIds) }`

// UncategorizeTransactions removes the saved categorization from the given
// transactions. The server settles each one separately, so a returned
// GraphQLError does not mean every transaction was left unchanged.
func (c *Client) UncategorizeTransactions(ctx context.Context, orgID string, transactionIDs []string) error {
	if len(transactionIDs) == 0 {
		return errors.New("at least one transaction id is required")
	}
	data, err := c.do(ctx, http.MethodPost, "/graphql", map[string]any{
		"query":     UncategorizeTransactionsMutation,
		"variables": map[string]any{"orgId": orgID, "transactionIds": transactionIDs},
	})
	if err != nil {
		return err
	}
	var response struct {
		Data struct {
			Uncategorized *bool `json:"uncategorizeTransactions"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return fmt.Errorf("decode GraphQL response: %w", err)
	}
	if len(response.Errors) > 0 {
		refusal := &apierr.GraphQLError{}
		for _, item := range response.Errors {
			if item.Message != "" {
				refusal.Messages = append(refusal.Messages, item.Message)
			}
		}
		return refusal
	}
	if response.Data.Uncategorized == nil || !*response.Data.Uncategorized {
		return errors.New("the server did not confirm that the transactions were uncategorized")
	}
	return nil
}
