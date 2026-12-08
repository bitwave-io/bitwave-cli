package operations

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	op "github.com/bitwave-io/bitwave-cli/internal/operation"
)

// spamOverrideFake is a concrete fake of the gateway, address-svc and
// asset-svc for the spam command. COIN.777 ("CLEARED") scores as spam in
// address-svc, but the organization has marked it not spam in asset-svc; the
// override sits on the second asset page so pagination is exercised.
type spamOverrideFake struct {
	mu             sync.Mutex
	assetsFail     bool
	assetPageReads []string
	addressLookups []string
	searchedAssets []string
	searchedNames  []string
	bulkIgnoredIDs []string
}

func (f *spamOverrideFake) serve(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case strings.HasPrefix(r.URL.Path, "/symbols/"):
			symbol := strings.TrimPrefix(r.URL.Path, "/symbols/")
			f.addressLookups = append(f.addressLookups, symbol)
			switch symbol {
			case "SPAM":
				_, _ = w.Write([]byte(`{"coinId":"999","symbol":"SPAM","spamScore":"0.9","decimals":""}`))
			case "CLEARED":
				_, _ = w.Write([]byte(`{"coinId":777,"symbol":"CLEARED","spamScore":0.95}`))
			default:
				http.NotFound(w, r)
			}
		case r.URL.Path == "/orgs/org-1/lookups":
			_, _ = w.Write([]byte(`{"values":["SPAM","COIN.555","FIAT.10","CLEARED"]}`))
		case r.URL.Path == "/v3/orgs/org-1":
			_, _ = w.Write([]byte(`{"id":"org-1","timezone":"UTC"}`))
		case r.URL.Path == "/dashboard/org-1/txns_summary/assets":
			_, _ = w.Write([]byte(`{"items":[{"assetId":"COIN.999","assetName":"SPAM"},{"assetId":"COIN.777","assetName":"CLEARED"}]}`))
		case r.URL.Path == "/v3/orgs/org-1/assets":
			f.assetPageReads = append(f.assetPageReads, r.URL.Query().Get("pageToken"))
			if f.assetsFail {
				http.Error(w, `{"error":"asset-svc unavailable"}`, http.StatusServiceUnavailable)
				return
			}
			if r.URL.Query().Get("pageSize") == "" {
				t.Errorf("asset list read without pageSize: %s", r.URL.RawQuery)
			}
			if r.URL.Query().Get("pageToken") == "" {
				_, _ = w.Write([]byte(`{"assets":[{"assetId":"COIN.999","assetClass":"coin","id":"999","effectiveIsSpam":true},{"assetId":"COIN.1","isSpamOverride":true,"effectiveIsSpam":true}],"nextPageToken":"page-2"}`))
				return
			}
			_, _ = w.Write([]byte(`{"assets":[{"assetId":"COIN.777","assetClass":"coin","id":"777","spamScore":0.95,"isSpamOverride":false,"effectiveIsSpam":false}]}`))
		case r.URL.Path == "/v3/orgs/org-1/transactions/search":
			var body struct {
				Filters struct {
					AssetIDs            []string `json:"assetIds"`
					AmountCurrencyNames []string `json:"amountCurrencyNames"`
				} `json:"filters"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			f.searchedAssets = append(f.searchedAssets, body.Filters.AssetIDs...)
			f.searchedNames = append(f.searchedNames, body.Filters.AmountCurrencyNames...)
			_, _ = w.Write([]byte(`{"transactions":[
				{"id":"txn-spam","lines":[{"amountCurrencyId":"COIN.999","amountCurrencyName":"SPAM"}]},
				{"id":"txn-cleared","lines":[{"amountCurrencyId":"COIN.777","amountCurrencyName":"CLEARED"}]}
			]}`))
		case r.URL.Path == "/v3/orgs/org-1/transactions/bulk-state":
			var body struct {
				TransactionIDs []string `json:"transactionIds"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			f.bulkIgnoredIDs = append(f.bulkIgnoredIDs, body.TransactionIDs...)
			_, _ = w.Write([]byte(`{"success":true,"processed":1,"successCount":1,"failed":[]}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func (f *spamOverrideFake) call(t *testing.T, server *httptest.Server, out *bytes.Buffer) *op.Call {
	return spamTestCall(t, op.Options{CoreBaseURL: server.URL, TransactionsBaseURL: server.URL, AddressBaseURL: server.URL}, out)
}

func TestSpamAnalyzeSkipsAssetsTheOrganizationMarkedNotSpam(t *testing.T) {
	fake := &spamOverrideFake{}
	server := fake.serve(t)
	var out bytes.Buffer
	if err := runTransactionSpamAnalyze(fake.call(t, server, &out), "org-1", nil, 1, 100, 100, 0.5, false, nil); err != nil {
		t.Fatal(err)
	}
	var result struct {
		OrgMarkedNotSpam []string `json:"orgMarkedNotSpamAssetIds"`
		IgnoreIDs        []string `json:"ignoreTransactionIds"`
		Plans            []struct {
			AssetID string `json:"assetId"`
		} `json:"spamAssetPlans"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("output = %s err=%v", out.String(), err)
	}
	if !slices.Equal(result.OrgMarkedNotSpam, []string{"COIN.777"}) {
		t.Fatalf("org-marked not spam = %#v, want COIN.777", result.OrgMarkedNotSpam)
	}
	if !slices.Equal(fake.searchedAssets, []string{"COIN.999"}) {
		t.Fatalf("searched assets = %#v: an asset the org cleared must not be searched for ignore candidates", fake.searchedAssets)
	}
	if len(result.Plans) != 1 || result.Plans[0].AssetID != "COIN.999" {
		t.Fatalf("plans = %#v", result.Plans)
	}
	if !slices.Equal(fake.assetPageReads, []string{"", "page-2"}) {
		t.Fatalf("asset pages read = %#v, want both pages", fake.assetPageReads)
	}
}

func TestSpamAnalyzeSkipsRawAssetIDTickersWithoutLookingThemUp(t *testing.T) {
	fake := &spamOverrideFake{}
	server := fake.serve(t)
	var out bytes.Buffer
	if err := runTransactionSpamAnalyze(fake.call(t, server, &out), "org-1", nil, 1, 100, 100, 0.5, false, nil); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Skipped     []string `json:"skippedAssetIdTickers"`
		AssetCount  int      `json:"assetCount"`
		LookupCount int      `json:"lookupCount"`
		Unresolved  []any    `json:"unresolvedLookups"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.Skipped, []string{"COIN.555", "FIAT.10"}) {
		t.Fatalf("skipped tickers = %#v", result.Skipped)
	}
	if result.AssetCount != 2 || result.LookupCount != 2 || len(result.Unresolved) != 0 {
		t.Fatalf("result = %#v, want only SPAM and CLEARED looked up", result)
	}
	for _, symbol := range fake.addressLookups {
		if strings.HasPrefix(symbol, "COIN.") || strings.HasPrefix(symbol, "FIAT.") {
			t.Fatalf("address-svc was asked to score raw asset id %s", symbol)
		}
	}
}

func TestSpamBulkIgnoreNeverIgnoresASelectedTickerTheOrganizationCleared(t *testing.T) {
	fake := &spamOverrideFake{}
	server := fake.serve(t)
	var out bytes.Buffer
	mutation := &transactionMutationFlags{yes: true, timeout: time.Minute}
	if err := runTransactionSpamAnalyze(fake.call(t, server, &out), "org-1", []string{"Cleared", "spam", "COIN.555"}, 1, 100, 100, 0.5, false, mutation); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Confirmed        []string `json:"confirmedSpamTickers"`
		OrgMarkedNotSpam []string `json:"orgMarkedNotSpamTickers"`
		Skipped          []string `json:"skippedAssetIdTickers"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.Confirmed, []string{"SPAM"}) || !slices.Equal(result.OrgMarkedNotSpam, []string{"CLEARED"}) || !slices.Equal(result.Skipped, []string{"COIN.555"}) {
		t.Fatalf("result = %#v", result)
	}
	if !slices.Equal(fake.searchedNames, []string{"SPAM"}) {
		t.Fatalf("searched tickers = %#v, the cleared ticker must not be searched", fake.searchedNames)
	}
	if !slices.Equal(fake.bulkIgnoredIDs, []string{"txn-spam"}) {
		t.Fatalf("bulk ignored = %#v", fake.bulkIgnoredIDs)
	}
}

func TestSpamAnalyzeStopsWhenTheOrganizationOverridesCannotBeRead(t *testing.T) {
	fake := &spamOverrideFake{assetsFail: true}
	server := fake.serve(t)
	var out bytes.Buffer
	mutation := &transactionMutationFlags{yes: true, timeout: time.Minute}
	err := runTransactionSpamAnalyze(fake.call(t, server, &out), "org-1", nil, 1, 100, 100, 0.5, false, mutation)
	if err == nil || !strings.Contains(err.Error(), "spam overrides") {
		t.Fatalf("err = %v, want the override read failure", err)
	}
	if len(fake.searchedAssets) != 0 || len(fake.bulkIgnoredIDs) != 0 {
		t.Fatalf("searched %#v, ignored %#v: nothing may proceed without the org's overrides", fake.searchedAssets, fake.bulkIgnoredIDs)
	}
}

// TestSpamBulkIgnoreByTickerSkipsTransactionsInACoinTheOrganizationCleared
// covers a ticker collision: address-svc scores "SPAM" as COIN.999, but a
// transaction found by the ticker filter is in COIN.777, which the org
// cleared. Only the COIN.999 transaction may be ignored.
func TestSpamBulkIgnoreByTickerSkipsTransactionsInACoinTheOrganizationCleared(t *testing.T) {
	fake := &spamOverrideFake{}
	server := fake.serve(t)
	collision := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v3/orgs/org-1/transactions/search" {
			_, _ = w.Write([]byte(`{"transactions":[
				{"id":"txn-spam","lines":[{"amountCurrencyId":"COIN.999","amountCurrencyName":"SPAM"}]},
				{"id":"txn-cleared-same-ticker","lines":[{"amountCurrencyId":"coin.777","amountCurrencyName":"SPAM"}]}
			]}`))
			return
		}
		server.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(collision.Close)
	var out bytes.Buffer
	mutation := &transactionMutationFlags{yes: true, timeout: time.Minute}
	if err := runTransactionSpamAnalyze(fake.call(t, collision, &out), "org-1", []string{"SPAM"}, 1, 100, 100, 0.5, false, mutation); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Plans []struct {
			ExcludedOrgNotSpamCount int `json:"excludedOrgNotSpamCount"`
		} `json:"tickerPlans"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fake.bulkIgnoredIDs, []string{"txn-spam"}) {
		t.Fatalf("bulk ignored = %#v, the transaction in the cleared coin must be excluded", fake.bulkIgnoredIDs)
	}
	if len(result.Plans) != 1 || result.Plans[0].ExcludedOrgNotSpamCount != 1 {
		t.Fatalf("plans = %#v", result.Plans)
	}
}
