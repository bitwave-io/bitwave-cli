package operations

import (
	"fmt"
	"strings"

	op "github.com/bitwave-io/bitwave-cli/internal/operation"
)

type transactionHistoryFlags struct {
	orgID, pageToken string
	limit            int
}

func newTransactionHistoryCmd() *op.Definition {
	var f transactionHistoryFlags
	cmd := &op.Definition{
		Use:   "history TRANSACTION_ID",
		Short: "Show who or what changed a transaction, and when (event history)",
		Long: `Read a transaction's event history (audit trail): each recorded change,
newest first, with who or what made it and when. Use it to answer why a
transaction is categorized the way it is, who categorized or changed it, and
which categorization rule was applied.

Each item has version, type (for example TxnCategorized), timestamp, optional
actorPrincipalId and actorName, a one-line summary, and data (the full event).
In TxnCategorized events, data.categorizationMethod says how it was set
(manual, inferred, rule, system, ops, or unknown) and data.categorizeByRuleId
names the rule; pass that ID to bitwave rule get (the rule may since have
changed or been deleted).

Returns up to --limit events (default 20, maximum 100). When the response has
nextPageToken, pass it as --page-token for the next, older page; the oldest
page has none. Read-only. Only organizations on event sourcing have history.`,
		Args: op.ExactArgs(1),
		RunE: func(cmd *op.Call, args []string) error { return runTransactionHistory(cmd, args[0], f) },
	}
	cmd.Flags().StringVar(&f.orgID, "org", "", "Organization ID override")
	cmd.Flags().IntVar(&f.limit, "limit", 20, "Events per page, newest first (1-100)")
	cmd.Flags().StringVar(&f.pageToken, "page-token", "", "Opaque nextPageToken from the previous page, for older events")
	cmd.Flags().Bool("json", true, "Emit machine-readable JSON (the only supported format)")
	return cmd
}

func runTransactionHistory(cmd *op.Call, rawID string, f transactionHistoryFlags) error {
	transactionID, err := normalizeTransactionID(rawID, "")
	if err != nil {
		return err
	}
	if f.limit < 1 || f.limit > 100 {
		return op.NewValidationError("--limit must be between 1 and 100")
	}
	orgID, err := resolveReportOrg(cmd.Context(), f.orgID)
	if err != nil {
		return err
	}
	client := newReportsClient(cmd.Context(), orgID)
	page, err := client.TransactionEvents(cmd.Context(), orgID, transactionID, f.limit, strings.TrimSpace(f.pageToken))
	if err != nil {
		return fmt.Errorf("get history for transaction %s: %w", transactionID, err)
	}
	_, err = cmd.OutOrStdout().Write(append(page, '\n'))
	return err
}
