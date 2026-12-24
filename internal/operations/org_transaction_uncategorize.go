package operations

import (
	"fmt"
	"strings"

	op "github.com/bitwave-io/bitwave-cli/internal/operation"
)

// maxUncategorizeIDs bounds one request: the server handles every
// transaction in the request at the same time, before it answers.
const maxUncategorizeIDs = 100

func newUncategorizeTransactionsCmd() *op.Definition {
	var f transactionMutationFlags
	cmd := &op.Definition{
		Use:   "uncategorize TRANSACTION_ID [TRANSACTION_ID...]",
		Short: "Remove the categorization from chosen organization transactions",
		Long: `Remove the saved category, contact and accounting details from up to 100
transactions, returning them to Uncategorized. This is the Transactions page's
Uncategorize action.

Each transaction is settled on its own. If some are refused (for example, dated
in a closed period) the command fails with the reason, and the others may
already be uncategorized: read the transactions back before trying again.`,
		Args: op.MinimumNArgs(1),
		RunE: func(cmd *op.Call, args []string) error {
			return runUncategorizeTransactions(cmd, uniqueNonEmpty(args), f)
		},
	}
	addMutationFlags(cmd, &f)
	return cmd
}

func runUncategorizeTransactions(cmd *op.Call, transactionIDs []string, f transactionMutationFlags) error {
	const operation = "uncategorize"
	switch {
	case len(transactionIDs) == 0:
		return mutationError(cmd, operation, f.jsonOutput, op.NewValidationError("at least one transaction ID is required"))
	case len(transactionIDs) > maxUncategorizeIDs:
		return mutationError(cmd, operation, f.jsonOutput, op.NewValidationError(
			fmt.Sprintf("at most %d transaction IDs are allowed per request; got %d", maxUncategorizeIDs, len(transactionIDs))))
	}
	orgID, err := resolveReportOrg(cmd.Context(), f.orgID)
	if err != nil {
		return mutationError(cmd, operation, f.jsonOutput, err)
	}
	if f.dryRun {
		return writeJSON(cmd.OutOrStdout(), mutationEnvelope{
			SchemaVersion: "1", Status: "preview", Operation: operation, Organization: orgID, DryRun: true,
			Request: map[string]any{
				"method": "POST", "path": "/graphql", "operation": "UncategorizeTransactions",
				"variables": map[string]any{"orgId": orgID, "transactionIds": transactionIDs},
			},
		})
	}
	if !f.yes {
		return mutationError(cmd, operation, f.jsonOutput, op.NewConfirmationRequired("refusing to change the organization without --yes (use --dry-run to preview)"))
	}
	if err := newReportsClient(cmd.Context(), orgID).UncategorizeTransactions(cmd.Context(), orgID, transactionIDs); err != nil {
		return mutationError(cmd, operation, f.jsonOutput, fmt.Errorf("uncategorize transactions: %w", err))
	}
	envelope := mutationEnvelope{SchemaVersion: "1", Status: "success", Operation: operation, Organization: orgID,
		Result: map[string]any{"uncategorized": len(transactionIDs), "transactionIds": transactionIDs}}
	return outputMutation(cmd, f.jsonOutput, envelope, fmt.Sprintf("Uncategorized %d transaction(s): %s\n", len(transactionIDs), strings.Join(transactionIDs, ", ")))
}
