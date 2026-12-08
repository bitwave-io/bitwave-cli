package addresssvc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLookupSymbolAndSpamThreshold(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/symbols/TUSD" || r.Header.Get("Accept") != "application/json" {
			t.Fatalf("request = %s accept=%s", r.URL.Path, r.Header.Get("Accept"))
		}
		_, _ = w.Write([]byte(`{"coinId":1031,"networkId":"eth","address":"0x0000000000085d4780b73119b644ae5ecd22b376","symbol":"TUSD","spamScore":0.5}`))
	}))
	defer server.Close()

	coin, err := New(server.URL).LookupSymbol(context.Background(), "TUSD")
	if err != nil {
		t.Fatal(err)
	}
	if coin.CoinID != 1031 || coin.Address != "0x0000000000085d4780b73119b644ae5ecd22b376" {
		t.Fatalf("coin = %#v", coin)
	}
	if !IsSpam(coin, DefaultSpamThreshold) {
		t.Fatalf("score %#v should meet the threshold", coin.SpamScore)
	}
}

func lookupBody(t *testing.T, body string) (*Coin, error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	return New(server.URL).LookupSymbol(context.Background(), "SCAM")
}

func TestLookupSymbolAcceptsNumbersSentAsStrings(t *testing.T) {
	coin, err := lookupBody(t, `{"coinId":"999","symbol":"SCAM","decimals":"18","spamScore":"0.9"}`)
	if err != nil {
		t.Fatal(err)
	}
	if coin.CoinID != 999 || coin.Decimals == nil || *coin.Decimals != 18 || coin.SpamScore == nil || *coin.SpamScore != 0.9 {
		t.Fatalf("coin = %#v", coin)
	}
	if !IsSpam(coin, DefaultSpamThreshold) {
		t.Fatal("a string score of 0.9 must meet the 0.5 threshold")
	}
}

func TestLookupSymbolKeepsAStringZeroScoreAndTreatsEmptyDecimalsAsUnknown(t *testing.T) {
	coin, err := lookupBody(t, `{"coinId":7,"symbol":"SCAM","decimals":"","spamScore":"0"}`)
	if err != nil {
		t.Fatal(err)
	}
	if coin.Decimals != nil {
		t.Fatalf("empty decimals = %d, want absent", *coin.Decimals)
	}
	if coin.SpamScore == nil || *coin.SpamScore != 0 || IsSpam(coin, DefaultSpamThreshold) {
		t.Fatalf("score = %#v, want a present zero that is not spam", coin.SpamScore)
	}
}

func TestLookupSymbolTreatsAnUnreadableScoreAsAbsent(t *testing.T) {
	coin, err := lookupBody(t, `{"coinId":7,"symbol":"SCAM","spamScore":"high","decimals":null}`)
	if err != nil {
		t.Fatal(err)
	}
	if coin.SpamScore != nil || coin.Decimals != nil {
		t.Fatalf("coin = %#v, want no score and no decimals", coin)
	}
}

func TestLookupSymbolRefusesAnUnreadableCoinID(t *testing.T) {
	if _, err := lookupBody(t, `{"coinId":"abc","symbol":"SCAM","spamScore":0.9}`); err == nil {
		t.Fatal("a coin id that is not an integer must be an error, not coin 0")
	}
}
