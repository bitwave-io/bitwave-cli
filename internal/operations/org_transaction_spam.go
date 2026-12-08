package operations

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	op "github.com/bitwave-io/bitwave-cli/internal/operation"

	"github.com/bitwave-io/bitwave-cli/internal/addresssvc"
	"github.com/bitwave-io/bitwave-cli/internal/orgreports"
)

// spamSymbolInputLimit bounds a symbol list read from a file or stdin. It is
// comfortably above 10,000 distinct symbols.
const spamSymbolInputLimit = 1 << 20

// newAddressClient builds the token-metadata client for this invocation. The
// endpoint and transport come from the caller's options, never from the
// process environment, so hosted callers keep control of network destinations.
func newAddressClient(ctx context.Context) *addresssvc.Client {
	o := op.RuntimeFrom(ctx).Options
	base := strings.TrimSpace(o.AddressBaseURL)
	if base == "" {
		base = addresssvc.DefaultBaseURL
	}
	c := addresssvc.New(base)
	if o.HTTPClient != nil {
		c.HTTPClient = o.HTTPClient
	}
	return c
}

type spamLookup struct {
	RequestedSymbol      string           `json:"requestedSymbol"`
	Status               string           `json:"status"`
	SpamScore            *float64         `json:"spamScore,omitempty"`
	MeetsSpamThreshold   bool             `json:"meetsSpamThreshold"`
	IgnoreRecommendation bool             `json:"ignoreRecommendation"`
	Coin                 *addresssvc.Coin `json:"coin,omitempty"`
	Error                string           `json:"error,omitempty"`
}

type spamAssetPlan struct {
	AssetID                  string     `json:"assetId"`
	AssetSymbol              string     `json:"assetSymbol"`
	Lookup                   spamLookup `json:"lookup"`
	CoinIDMatches            bool       `json:"coinIdMatches"`
	IgnoreTransactionIDs     []string   `json:"ignoreTransactionIds,omitempty"`
	ExcludedMixedTokenCount  int        `json:"excludedMixedTokenCount"`
	ExcludedUnexpectedCount  int        `json:"excludedUnexpectedCount"`
	TransactionPageTruncated bool       `json:"transactionPageTruncated"`
}

type spamAnalyzeFlags struct {
	orgID                                   string
	tickers                                 []string
	concurrency, maxAssets, maxTransactions int
	threshold                               float64
	includeCategorized                      bool
	mutation                                transactionMutationFlags
}

func newTransactionSpamCmd() *op.Definition {
	cmd := &op.Definition{
		Use:   "spam",
		Short: "Check token spam scores and plan uncategorized transaction ignores",
		Long: `Use Bitwave's address service to check token symbols in bounded,
concurrent batches. A score at or above 0.5 is Bitwave's default spam
threshold. Transaction analysis is uncategorized-only unless explicitly
directed otherwise and excludes every transaction containing a second token.`,
	}
	cmd.AddCommand(newTransactionSpamCheckCmd(), newTransactionSpamAnalyzeCmd(), newTransactionSpamBulkIgnoreCmd())
	return cmd
}

func newTransactionSpamCheckCmd() *op.Definition {
	var file string
	var concurrency int
	var threshold float64
	cmd := &op.Definition{
		Use:   "check [SYMBOL...]",
		Short: "Look up many token ticker spam scores concurrently",
		RunE: func(cmd *op.Call, args []string) error {
			symbols := append([]string(nil), args...)
			if file != "" {
				fromFile, err := readSpamSymbols(cmd.Context(), file, cmd.InOrStdin())
				if err != nil {
					return err
				}
				symbols = append(symbols, fromFile...)
			}
			symbols = normalizedSpamSymbols(symbols)
			if len(symbols) == 0 {
				return op.NewValidationError("supply at least one symbol or --input")
			}
			if len(symbols) > 10000 {
				return op.NewValidationError("a spam check accepts at most 10000 distinct symbols")
			}
			if err := validateSpamOptions(concurrency, threshold); err != nil {
				return err
			}
			lookups := lookupSpamSymbols(cmd.Context(), newAddressClient(cmd.Context()), symbols, concurrency, threshold)
			return writeJSON(cmd.OutOrStdout(), map[string]any{
				"schemaVersion": "1", "source": newAddressClient(cmd.Context()).BaseURL, "threshold": threshold,
				"symbolCount": len(symbols), "results": lookups,
				"policy": "A score at or above the threshold is a spam candidate. Match coin ID and network to organization transaction data before ignoring transactions.",
			})
		},
	}
	cmd.Flags().StringVar(&file, "input", "", "File, or - for stdin, containing newline- or comma-separated token symbols")
	cmd.Flags().IntVar(&concurrency, "concurrency", 20, "Concurrent address-service lookups (1-100)")
	cmd.Flags().Float64Var(&threshold, "threshold", addresssvc.DefaultSpamThreshold, "Spam-score threshold")
	cmd.Flags().Bool("json", true, "Emit machine-readable JSON (the only supported format)")
	return cmd
}

func newTransactionSpamAnalyzeCmd() *op.Definition {
	return newTransactionSpamOrgCmd(false)
}

func newTransactionSpamBulkIgnoreCmd() *op.Definition {
	return newTransactionSpamOrgCmd(true)
}

func newTransactionSpamOrgCmd(apply bool) *op.Definition {
	var f spamAnalyzeFlags
	f.concurrency = 20
	f.maxAssets = 5000
	f.maxTransactions = 100
	f.threshold = addresssvc.DefaultSpamThreshold
	f.mutation.timeout = 15 * time.Minute
	use := "analyze"
	short := "Find uncategorized transactions containing confirmed spam tokens"
	if apply {
		use = "bulk-ignore"
		short = "Find and bulk-ignore transactions containing only one confirmed spam token"
	}
	cmd := &op.Definition{
		Use:   use,
		Short: short,
		RunE: func(cmd *op.Call, _ []string) error {
			if err := validateSpamOptions(f.concurrency, f.threshold); err != nil {
				return err
			}
			if f.maxAssets < 1 || f.maxAssets > 10000 {
				return op.NewValidationError("--max-assets must be between 1 and 10000")
			}
			if f.maxTransactions < 1 || f.maxTransactions > 100 {
				return op.NewValidationError("--max-transactions-per-asset must be between 1 and 100")
			}
			if apply && f.mutation.timeout <= 0 {
				return op.NewValidationError("--timeout must be greater than zero")
			}
			if apply && f.threshold < addresssvc.DefaultSpamThreshold {
				// A lower threshold would turn merely suspicious tokens into ignore
				// targets. Review lower scores with analyze, then ignore explicitly.
				return op.NewValidationError(fmt.Sprintf("--threshold for bulk-ignore must be at least %.1f; use analyze to review lower scores", addresssvc.DefaultSpamThreshold))
			}
			resolvedOrg, err := resolveReportOrg(cmd.Context(), f.orgID)
			if err != nil {
				return err
			}
			var mutation *transactionMutationFlags
			if apply {
				f.mutation.orgID = resolvedOrg
				mutation = &f.mutation
			}
			return runTransactionSpamAnalyze(cmd, resolvedOrg, f.tickers, f.concurrency, f.maxAssets, f.maxTransactions, f.threshold, f.includeCategorized, mutation)
		},
	}
	cmd.Flags().StringVar(&f.orgID, "org", "", "Organization ID override")
	cmd.Flags().StringSliceVar(&f.tickers, "ticker", nil, "Ticker selected from the transaction UI filter (repeatable; skips full-org discovery)")
	cmd.Flags().IntVar(&f.concurrency, "concurrency", f.concurrency, "Concurrent address-service lookups (1-100)")
	cmd.Flags().IntVar(&f.maxAssets, "max-assets", f.maxAssets, "Maximum distinct organization assets to check (1-10000)")
	cmd.Flags().IntVar(&f.maxTransactions, "max-transactions-per-asset", f.maxTransactions, "Maximum ignore-ready transactions returned per spam asset (1-100)")
	cmd.Flags().Float64Var(&f.threshold, "threshold", f.threshold, "Spam-score threshold")
	if !apply {
		cmd.Flags().BoolVar(&f.includeCategorized, "include-categorized", false, "Include categorized transactions in read-only analysis")
	}
	if apply {
		cmd.Flags().BoolVar(&f.mutation.yes, "yes", false, "Confirm the bulk ignore mutation")
		cmd.Flags().BoolVar(&f.mutation.dryRun, "dry-run", false, "Print the exact bulk ignore request without changing the organization")
		cmd.Flags().StringVar(&f.mutation.bulkActionID, "bulk-action-id", "", "Optional idempotency key for the server workflow")
		cmd.Flags().BoolVar(&f.mutation.noWait, "no-wait", false, "Return immediately if the server starts an asynchronous workflow")
		cmd.Flags().DurationVar(&f.mutation.timeout, "timeout", f.mutation.timeout, "Maximum time to wait for the asynchronous workflow")
	}
	cmd.Flags().Bool("json", true, "Emit machine-readable JSON (the only supported format)")
	return cmd
}

func runTransactionSpamAnalyze(cmd *op.Call, orgID string, selectedTickers []string, concurrency, maxAssets, maxTransactions int, threshold float64, includeCategorized bool, mutation *transactionMutationFlags) error {
	client := newReportsClient(cmd.Context(), orgID)
	addressClient := newAddressClient(cmd.Context())
	filters := orgreports.TransactionExportFilters{IgnoredStatuses: []string{"Unignored"}}
	transactionScope := "uncategorized-only"
	if !includeCategorized {
		filters.CategorizationStatuses = []string{"Uncategorized"}
	} else {
		transactionScope = "all-categorization-statuses"
	}
	selectedTickers = normalizedSpamSymbols(selectedTickers)
	if len(selectedTickers) > 0 {
		selectedTickers, rawAssetIDTickers := splitRawAssetIDTickers(selectedTickers)
		lookups := lookupSpamSymbols(cmd.Context(), addressClient, selectedTickers, concurrency, threshold)
		notSpam := map[string]bool{}
		if anySpamLookup(lookups) {
			var err error
			if notSpam, err = orgNotSpamAssetIDs(cmd.Context(), client, orgID); err != nil {
				return err
			}
		}
		confirmedSpamTickers := []string{}
		orgMarkedNotSpam := []string{}
		for _, lookup := range lookups {
			if !lookup.MeetsSpamThreshold || lookup.Coin == nil {
				continue
			}
			if notSpam[coinAssetID(lookup.Coin.CoinID)] {
				orgMarkedNotSpam = append(orgMarkedNotSpam, lookup.RequestedSymbol)
				continue
			}
			confirmedSpamTickers = append(confirmedSpamTickers, lookup.RequestedSymbol)
		}
		return runSelectedTickerIgnore(cmd, client, orgID, confirmedSpamTickers, maxTransactions, filters, transactionScope, mutation, lookups, rawAssetIDTickers, orgMarkedNotSpam, notSpam)
	}
	tickerValues, err := client.TransactionTickerValues(cmd.Context(), orgID)
	if err != nil {
		return fmt.Errorf("discover transaction tickers from the transaction-grid lookup: %w", err)
	}
	symbols, rawAssetIDTickers := splitRawAssetIDTickers(normalizedSpamSymbols(tickerValues))
	assetsTruncated := len(symbols) > maxAssets
	if assetsTruncated {
		symbols = symbols[:maxAssets]
	}
	lookups := lookupSpamSymbols(cmd.Context(), addressClient, symbols, concurrency, threshold)
	lookupBySymbol := make(map[string]spamLookup, len(lookups))
	cleanCount := 0
	reviewLookups := []spamLookup{}
	unresolvedLookups := []spamLookup{}
	for _, lookup := range lookups {
		lookupBySymbol[lookup.RequestedSymbol] = lookup
		switch lookup.Status {
		case "clean":
			cleanCount++
		case "review":
			reviewLookups = append(reviewLookups, lookup)
		case "unresolved":
			unresolvedLookups = append(unresolvedLookups, lookup)
		}
	}
	assetNames := map[string]string{}
	assetBySymbol := map[string][]string{}
	assetMappingError := ""
	spamLookupCount := 0
	for _, lookup := range lookups {
		if lookup.MeetsSpamThreshold && lookup.Coin != nil {
			spamLookupCount++
		}
	}
	notSpam := map[string]bool{}
	if spamLookupCount > 0 {
		if notSpam, err = orgNotSpamAssetIDs(cmd.Context(), client, orgID); err != nil {
			return err
		}
		summaryAssets, summaryErr := client.TransactionSummaryAssets(cmd.Context(), orgID)
		if summaryErr != nil {
			assetMappingError = summaryErr.Error()
		} else {
			assetNames = make(map[string]string, len(summaryAssets))
			for _, asset := range summaryAssets {
				assetNames[asset.AssetID] = asset.AssetName
				normalized := strings.ToUpper(strings.TrimSpace(asset.AssetName))
				if normalized != "" && asset.AssetID != "" {
					assetBySymbol[normalized] = append(assetBySymbol[normalized], asset.AssetID)
				}
			}
		}
	}
	plans := []spamAssetPlan{}
	allIgnoreIDs := []string{}
	unresolvedSpamSymbols := []string{}
	orgMarkedNotSpamAssetIDs := []string{}
	for _, symbol := range symbols {
		lookup := lookupBySymbol[symbol]
		if !lookup.MeetsSpamThreshold || lookup.Coin == nil {
			continue
		}
		if len(assetBySymbol[symbol]) == 0 {
			unresolvedSpamSymbols = append(unresolvedSpamSymbols, symbol)
			continue
		}
		for _, assetID := range assetBySymbol[symbol] {
			if notSpam[strings.ToUpper(assetID)] {
				orgMarkedNotSpamAssetIDs = append(orgMarkedNotSpamAssetIDs, assetID)
				continue
			}
			coinMatches := assetCoinID(assetID) == lookup.Coin.CoinID && lookup.Coin.CoinID != 0
			plan := spamAssetPlan{AssetID: assetID, AssetSymbol: assetNames[assetID], Lookup: lookup, CoinIDMatches: coinMatches}
			if !coinMatches {
				plans = append(plans, plan)
				continue
			}
			response, searchErr := client.SearchTransactions(cmd.Context(), orgID, orgreports.TransactionSearchRequest{
				Timezone: "UTC", Limit: maxTransactions, SortBy: "timestamp", SortDirection: "desc",
				Filters: orgreports.TransactionExportFilters{
					AssetIDs: []string{assetID}, CategorizationStatuses: filters.CategorizationStatuses, IgnoredStatuses: []string{"Unignored"},
				},
			})
			if searchErr != nil {
				plan.Lookup.Error = "find matching transactions: " + searchErr.Error()
				plans = append(plans, plan)
				continue
			}
			plan.TransactionPageTruncated = response.NextToken != ""
			for _, raw := range response.Transactions {
				var transaction struct {
					ID    string                   `json:"id"`
					Lines []compactTransactionLine `json:"lines"`
				}
				if json.Unmarshal(raw, &transaction) != nil || transaction.ID == "" || len(transaction.Lines) == 0 {
					plan.ExcludedUnexpectedCount++
					continue
				}
				onlySpamAsset := true
				for _, line := range transaction.Lines {
					if line.AmountCurrencyID == "" || line.AmountCurrencyID != assetID {
						onlySpamAsset = false
						break
					}
				}
				if !onlySpamAsset {
					plan.ExcludedMixedTokenCount++
					continue
				}
				plan.IgnoreTransactionIDs = append(plan.IgnoreTransactionIDs, transaction.ID)
				allIgnoreIDs = append(allIgnoreIDs, transaction.ID)
			}
			plans = append(plans, plan)
		}
	}
	allIgnoreIDs = uniqueNonEmpty(allIgnoreIDs)
	sort.Slice(plans, func(i, j int) bool {
		if len(plans[i].IgnoreTransactionIDs) != len(plans[j].IgnoreTransactionIDs) {
			return len(plans[i].IgnoreTransactionIDs) > len(plans[j].IgnoreTransactionIDs)
		}
		return plans[i].AssetID < plans[j].AssetID
	})
	output := map[string]any{
		"schemaVersion": "1", "organization": orgID, "source": addressClient.BaseURL, "threshold": threshold,
		"transactionScope": transactionScope, "assetDiscovery": "transaction-grid-ticker-lookup", "assetCount": len(symbols), "assetsTruncated": assetsTruncated,
		"lookupCount": len(lookups), "cleanLookupCount": cleanCount, "reviewLookups": reviewLookups,
		"unresolvedLookups": unresolvedLookups, "unresolvedSpamSymbols": unresolvedSpamSymbols,
		"skippedAssetIdTickers": rawAssetIDTickers, "orgMarkedNotSpamAssetIds": orgMarkedNotSpamAssetIDs,
		"spamAssetPlans": plans, "ignoreReadyCount": len(allIgnoreIDs), "ignoreTransactionIds": allIgnoreIDs,
		"policy": []string{
			"Only scores at or above the Bitwave spam threshold are ignore candidates.",
			"Coin ID must match the organization asset ID; ticker text alone is insufficient when symbols collide.",
			"An asset the organization marked not spam (asset-svc spam override) is never an ignore candidate, whatever its score. Spam overrides do not add assets below the score threshold.",
			"Raw asset-id tickers (COIN.n, FIAT.n) have no symbol to score and are skipped.",
			"A transaction is ignore-ready only when every token-bearing line contains the same confirmed spam asset. Any mixed-token transaction is excluded.",
			"Use `bitwave transaction spam bulk-ignore --yes` to execute this plan. Rerun when transactionPageTruncated is true.",
		},
	}
	if assetMappingError != "" {
		output["assetMappingError"] = assetMappingError
	}
	if mutation == nil {
		return writeJSON(cmd.OutOrStdout(), output)
	}
	request := orgreports.BulkStateRequest{BulkActionID: mutation.bulkActionID, TransactionIDs: allIgnoreIDs, Update: orgreports.TransactionStateIgnore}
	preview := map[string]any{"method": "POST", "path": fmt.Sprintf("/v3/orgs/%s/transactions/bulk-state", orgID), "body": request}
	if mutation.dryRun {
		output["bulkIgnore"] = map[string]any{"status": "preview", "dryRun": true, "request": preview}
		return writeJSON(cmd.OutOrStdout(), output)
	}
	if !mutation.yes {
		return op.NewConfirmationRequired("refusing to bulk-ignore transactions without --yes (use --dry-run to preview)")
	}
	if len(allIgnoreIDs) == 0 {
		output["bulkIgnore"] = map[string]any{"status": "noop", "processed": 0}
		return writeJSON(cmd.OutOrStdout(), output)
	}
	const bulkStateBatchSize = 100
	batchResults := []*orgreports.BulkStateResponse{}
	totalProcessed := 0
	totalSucceeded := 0
	allSucceeded := true
	allFailed := []orgreports.TransactionFailure{}
	for start := 0; start < len(allIgnoreIDs); start += bulkStateBatchSize {
		end := min(start+bulkStateBatchSize, len(allIgnoreIDs))
		batchActionID := mutation.bulkActionID
		if batchActionID != "" && len(allIgnoreIDs) > bulkStateBatchSize {
			batchActionID = fmt.Sprintf("%s-%d", batchActionID, start/bulkStateBatchSize+1)
		}
		batchRequest := orgreports.BulkStateRequest{
			BulkActionID: batchActionID, TransactionIDs: allIgnoreIDs[start:end], Update: orgreports.TransactionStateIgnore,
		}
		result, err := client.BulkUpdateTransactionState(cmd.Context(), orgID, batchRequest)
		if err != nil {
			return fmt.Errorf("bulk-ignore scored spam-token transaction batch %d: %w", start/bulkStateBatchSize+1, err)
		}
		if result.WorkflowID != "" && !mutation.noWait && strings.EqualFold(result.Status, "RUNNING") {
			ctx, cancel := context.WithTimeout(cmd.Context(), mutation.timeout)
			result, err = waitForBulkStateWorkflow(ctx, client, orgID, result.WorkflowID)
			cancel()
			if err != nil {
				return err
			}
		}
		batchResults = append(batchResults, result)
		totalProcessed += result.Processed
		totalSucceeded += result.SuccessCount
		allFailed = append(allFailed, result.Failed...)
		if !result.Success && !(mutation.noWait && strings.EqualFold(result.Status, "RUNNING")) {
			allSucceeded = false
		}
	}
	output["bulkIgnore"] = map[string]any{
		"success": allSucceeded, "processed": totalProcessed, "successCount": totalSucceeded,
		"failed": allFailed, "batchCount": len(batchResults), "batches": batchResults,
	}
	if err := writeJSON(cmd.OutOrStdout(), output); err != nil {
		return err
	}
	if !allSucceeded {
		return fmt.Errorf("bulk ignore processed %d transaction(s): %d succeeded, %d failed", totalProcessed, totalSucceeded, len(allFailed))
	}
	return nil
}

func runSelectedTickerIgnore(cmd *op.Call, client *orgreports.Client, orgID string, symbols []string, maxTransactions int, filters orgreports.TransactionExportFilters, transactionScope string, mutation *transactionMutationFlags, scoreLookups []spamLookup, rawAssetIDTickers, orgMarkedNotSpam []string, notSpam map[string]bool) error {
	// Explicit ticker selection mirrors the transaction-grid UI. Mutations stay
	// uncategorized-only even if a caller accidentally supplies
	// --include-categorized; categorized work must never be swept up by a spam
	// convenience command.
	filters.CategorizationStatuses = []string{"Uncategorized"}
	transactionScope = "uncategorized-only"
	plans := make([]map[string]any, 0, len(symbols))
	allIgnoreIDs := []string{}
	for _, symbol := range symbols {
		response, err := client.SearchTransactions(cmd.Context(), orgID, orgreports.TransactionSearchRequest{
			Timezone: "UTC", Limit: maxTransactions, SortBy: "timestamp", SortDirection: "desc",
			Filters: orgreports.TransactionExportFilters{
				AmountCurrencyNames:    []string{symbol},
				CategorizationStatuses: filters.CategorizationStatuses,
				IgnoredStatuses:        []string{"Unignored"},
			},
		})
		plan := map[string]any{
			"ticker": symbol, "filter": "amountCurrencyNames", "ignoreTransactionIds": []string{},
			"excludedMixedTokenCount": 0, "excludedUnexpectedCount": 0, "excludedOrgNotSpamCount": 0,
			"transactionPageTruncated": false,
		}
		if err != nil {
			plan["error"] = err.Error()
			plans = append(plans, plan)
			continue
		}
		plan["transactionPageTruncated"] = response.NextToken != ""
		ignoreIDs := []string{}
		excludedMixed := 0
		excludedUnexpected := 0
		excludedOrgNotSpam := 0
		for _, raw := range response.Transactions {
			var transaction struct {
				ID    string                   `json:"id"`
				Lines []compactTransactionLine `json:"lines"`
			}
			if json.Unmarshal(raw, &transaction) != nil || transaction.ID == "" || len(transaction.Lines) == 0 {
				excludedUnexpected++
				continue
			}
			// Tickers collide: a symbol address-svc scores as spam can also
			// name a different coin the organization cleared. Never ignore a
			// transaction that touches a cleared coin.
			touchesClearedCoin := false
			for _, line := range transaction.Lines {
				if notSpam[strings.ToUpper(strings.TrimSpace(line.AmountCurrencyID))] {
					touchesClearedCoin = true
					break
				}
			}
			if touchesClearedCoin {
				excludedOrgNotSpam++
				continue
			}
			onlySelectedTicker := true
			for _, line := range transaction.Lines {
				if strings.ToUpper(strings.TrimSpace(line.AmountCurrencyName)) != symbol {
					onlySelectedTicker = false
					break
				}
			}
			if !onlySelectedTicker {
				excludedMixed++
				continue
			}
			ignoreIDs = append(ignoreIDs, transaction.ID)
			allIgnoreIDs = append(allIgnoreIDs, transaction.ID)
		}
		plan["ignoreTransactionIds"] = ignoreIDs
		plan["excludedMixedTokenCount"] = excludedMixed
		plan["excludedUnexpectedCount"] = excludedUnexpected
		plan["excludedOrgNotSpamCount"] = excludedOrgNotSpam
		plans = append(plans, plan)
	}
	allIgnoreIDs = uniqueNonEmpty(allIgnoreIDs)
	output := map[string]any{
		"schemaVersion": "1", "organization": orgID,
		"transactionScope": transactionScope,
		"assetDiscovery":   "explicit-transaction-grid-ticker-filter",
		"selectedTickers": func() []string {
			selected := make([]string, 0, len(scoreLookups))
			for _, lookup := range scoreLookups {
				selected = append(selected, lookup.RequestedSymbol)
			}
			return selected
		}(),
		"scoreLookups":            scoreLookups,
		"confirmedSpamTickers":    symbols,
		"skippedAssetIdTickers":   rawAssetIDTickers,
		"orgMarkedNotSpamTickers": orgMarkedNotSpam,
		"tickerPlans":             plans,
		"ignoreReadyCount":        len(allIgnoreIDs),
		"ignoreTransactionIds":    allIgnoreIDs,
		"policy": []string{
			"Ticker values are sent through the same amountCurrencyNames filter used by the transaction UI.",
			"Every selected ticker must meet the configured address-service spam-score threshold before transaction selection.",
			"A ticker whose coin the organization marked not spam (asset-svc spam override) is never selected, and a transaction with a line in any coin the organization marked not spam is excluded even when its ticker matches.",
			"Only not-spam overrides are applied; an organization's spam override does not add a coin below the score threshold.",
			"Only Uncategorized and Unignored transactions are eligible.",
			"Any transaction containing a different or unidentified token line is excluded.",
		},
	}
	if mutation == nil {
		return writeJSON(cmd.OutOrStdout(), output)
	}
	request := orgreports.BulkStateRequest{BulkActionID: mutation.bulkActionID, TransactionIDs: allIgnoreIDs, Update: orgreports.TransactionStateIgnore}
	preview := map[string]any{"method": "POST", "path": fmt.Sprintf("/v3/orgs/%s/transactions/bulk-state", orgID), "body": request}
	if mutation.dryRun {
		output["bulkIgnore"] = map[string]any{"status": "preview", "dryRun": true, "request": preview}
		return writeJSON(cmd.OutOrStdout(), output)
	}
	if !mutation.yes {
		return op.NewConfirmationRequired("refusing to bulk-ignore transactions without --yes (use --dry-run to preview)")
	}
	if len(allIgnoreIDs) == 0 {
		output["bulkIgnore"] = map[string]any{"status": "noop", "processed": 0}
		return writeJSON(cmd.OutOrStdout(), output)
	}
	const bulkStateBatchSize = 100
	batchResults := []*orgreports.BulkStateResponse{}
	totalProcessed := 0
	totalSucceeded := 0
	allSucceeded := true
	allFailed := []orgreports.TransactionFailure{}
	for start := 0; start < len(allIgnoreIDs); start += bulkStateBatchSize {
		end := min(start+bulkStateBatchSize, len(allIgnoreIDs))
		batchActionID := mutation.bulkActionID
		if batchActionID != "" && len(allIgnoreIDs) > bulkStateBatchSize {
			batchActionID = fmt.Sprintf("%s-%d", batchActionID, start/bulkStateBatchSize+1)
		}
		batchRequest := orgreports.BulkStateRequest{
			BulkActionID: batchActionID, TransactionIDs: allIgnoreIDs[start:end], Update: orgreports.TransactionStateIgnore,
		}
		result, err := client.BulkUpdateTransactionState(cmd.Context(), orgID, batchRequest)
		if err != nil {
			return fmt.Errorf("bulk-ignore UI-filtered spam-token transaction batch %d: %w", start/bulkStateBatchSize+1, err)
		}
		if result.WorkflowID != "" && !mutation.noWait && strings.EqualFold(result.Status, "RUNNING") {
			ctx, cancel := context.WithTimeout(cmd.Context(), mutation.timeout)
			result, err = waitForBulkStateWorkflow(ctx, client, orgID, result.WorkflowID)
			cancel()
			if err != nil {
				return err
			}
		}
		batchResults = append(batchResults, result)
		totalProcessed += result.Processed
		totalSucceeded += result.SuccessCount
		allFailed = append(allFailed, result.Failed...)
		if !result.Success && !(mutation.noWait && strings.EqualFold(result.Status, "RUNNING")) {
			allSucceeded = false
		}
	}
	output["bulkIgnore"] = map[string]any{
		"success": allSucceeded, "processed": totalProcessed, "successCount": totalSucceeded,
		"failed": allFailed, "batchCount": len(batchResults), "batches": batchResults,
	}
	if err := writeJSON(cmd.OutOrStdout(), output); err != nil {
		return err
	}
	if !allSucceeded {
		return fmt.Errorf("bulk ignore processed %d transaction(s): %d succeeded, %d failed", totalProcessed, totalSucceeded, len(allFailed))
	}
	return nil
}

func lookupSpamSymbols(ctx context.Context, client *addresssvc.Client, symbols []string, concurrency int, threshold float64) []spamLookup {
	results := make([]spamLookup, len(symbols))
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(concurrency, len(symbols)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range jobs {
				symbol := symbols[index]
				coin, err := client.LookupSymbol(ctx, symbol)
				result := spamLookup{RequestedSymbol: symbol}
				if err != nil {
					result.Status = "unresolved"
					result.Error = err.Error()
				} else {
					result.Coin = coin
					result.SpamScore = coin.SpamScore
					result.MeetsSpamThreshold = addresssvc.IsSpam(coin, threshold)
					result.IgnoreRecommendation = result.MeetsSpamThreshold
					switch {
					case result.MeetsSpamThreshold:
						result.Status = "spam"
					case coin.SpamScore != nil && *coin.SpamScore > 0:
						result.Status = "review"
					default:
						result.Status = "clean"
					}
				}
				results[index] = result
			}
		}()
	}
	for index := range symbols {
		jobs <- index
	}
	close(jobs)
	workers.Wait()
	return results
}

func validateSpamOptions(concurrency int, threshold float64) error {
	if concurrency < 1 || concurrency > 100 {
		return op.NewValidationError("--concurrency must be between 1 and 100")
	}
	if threshold < 0 {
		return op.NewValidationError("--threshold must be zero or greater")
	}
	return nil
}

func readSpamSymbols(ctx context.Context, path string, stdin io.Reader) ([]string, error) {
	data, err := readLimitedInput(ctx, path, stdin, spamSymbolInputLimit)
	if err != nil {
		return nil, fmt.Errorf("read symbol input: %w", err)
	}
	result := []string{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		result = append(result, strings.FieldsFunc(scanner.Text(), func(r rune) bool { return r == ',' || r == '\t' || r == ' ' })...)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read symbol input: %w", err)
	}
	return result, nil
}

func normalizedSpamSymbols(values []string) []string {
	for index := range values {
		values[index] = strings.ToUpper(strings.TrimSpace(values[index]))
	}
	return uniqueNonEmpty(values)
}

// rawAssetIDTicker matches grid tickers that are bare asset ids. The
// transaction grid shows COIN.n or FIAT.n when an asset has no symbol; such a
// value is not a symbol address-svc can score.
var rawAssetIDTicker = regexp.MustCompile(`^(COIN|FIAT)\.\d+$`)

// splitRawAssetIDTickers separates normalized tickers into scoreable symbols
// and raw asset ids.
func splitRawAssetIDTickers(symbols []string) (scoreable, rawAssetIDs []string) {
	scoreable, rawAssetIDs = []string{}, []string{}
	for _, symbol := range symbols {
		if rawAssetIDTicker.MatchString(symbol) {
			rawAssetIDs = append(rawAssetIDs, symbol)
			continue
		}
		scoreable = append(scoreable, symbol)
	}
	return scoreable, rawAssetIDs
}

func anySpamLookup(lookups []spamLookup) bool {
	for _, lookup := range lookups {
		if lookup.MeetsSpamThreshold && lookup.Coin != nil {
			return true
		}
	}
	return false
}

// orgNotSpamAssetIDs returns the upper-cased asset ids the organization has
// explicitly marked not spam. A failed read stops the command: without it
// the plan could recommend ignoring an asset the organization cleared.
func orgNotSpamAssetIDs(ctx context.Context, client *orgreports.Client, orgID string) (map[string]bool, error) {
	overrides, err := client.OrgAssetSpamOverrides(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("read the organization's spam overrides from asset-svc: %w", err)
	}
	notSpam := map[string]bool{}
	for _, override := range overrides {
		if !override.IsSpam {
			notSpam[strings.ToUpper(strings.TrimSpace(override.AssetID))] = true
		}
	}
	return notSpam, nil
}

func coinAssetID(coinID int64) string {
	if coinID == 0 {
		return ""
	}
	return "COIN." + strconv.FormatInt(coinID, 10)
}

func assetCoinID(assetID string) int64 {
	value := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(assetID)), "COIN.")
	coinID, _ := strconv.ParseInt(value, 10, 64)
	return coinID
}
