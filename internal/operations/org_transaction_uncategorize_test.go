package operations

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bitwave-io/bitwave-cli/internal/apierr"
)

// uncategorizeServer answers every request with one reply and records the
// GraphQL variables it was sent.
func uncategorizeServer(t *testing.T, status int, reply string) *[]map[string]any {
	t.Helper()
	var sent []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		if err := json.Unmarshal(raw, &body); err != nil || r.Method != http.MethodPost || r.URL.Path != "/graphql" ||
			!strings.Contains(body.Query, "uncategorizeTransactions(orgId: $orgId, transactionIds: $transactionIds)") {
			t.Errorf("unexpected request %s %s: %s", r.Method, r.URL.Path, raw)
		}
		sent = append(sent, body.Variables)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(server.Close)
	t.Setenv("BITWAVE_BASE_URL_CORE", server.URL)
	t.Setenv("BITWAVE_TOKEN", "token")
	return &sent
}

func TestUncategorizeSendsOnlyTheChosenTransactions(t *testing.T) {
	sent := uncategorizeServer(t, 200, `{"data":{"uncategorizeTransactions":true}}`)
	envelope, out, err := runMutationCommand(t, "uncategorize", "ETH.0x1", " ETH.0x2 ", "ETH.0x1", "--org", "org-1", "--yes", "--json")
	if err != nil {
		t.Fatal(err, out)
	}
	if len(*sent) != 1 || fmt.Sprint((*sent)[0]) != "map[orgId:org-1 transactionIds:[ETH.0x1 ETH.0x2]]" {
		t.Fatalf("sent = %v", *sent)
	}
	if envelope.Status != "success" || envelope.Operation != "uncategorize" || envelope.Result.(map[string]any)["uncategorized"] != float64(2) {
		t.Fatalf("envelope = %#v", envelope)
	}
}

func TestUncategorizePreviewsAndRefusesWithoutSending(t *testing.T) {
	sent := uncategorizeServer(t, 200, `{"data":{"uncategorizeTransactions":true}}`)
	envelope, out, err := runMutationCommand(t, "uncategorize", "t1", "--org", "org-1", "--dry-run", "--json")
	if err != nil || envelope.Status != "preview" || !envelope.DryRun {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	request := envelope.Request.(map[string]any)
	if request["operation"] != "UncategorizeTransactions" || fmt.Sprint(request["variables"]) != "map[orgId:org-1 transactionIds:[t1]]" {
		t.Fatalf("request = %v", request)
	}
	envelope, _, err = runMutationCommand(t, "uncategorize", "t1", "--org", "org-1", "--json")
	if err == nil || envelope.Error == nil || envelope.Error.Code != "confirmation_required" {
		t.Fatalf("err = %v, envelope = %#v", err, envelope)
	}
	tooMany := []string{"uncategorize", "--org", "org-1", "--yes", "--json"}
	for i := 0; i <= maxUncategorizeIDs; i++ {
		tooMany = append(tooMany, fmt.Sprintf("t%d", i))
	}
	if _, _, err = runMutationCommand(t, tooMany...); err == nil || !strings.Contains(err.Error(), "at most 100 transaction IDs") {
		t.Fatalf("err = %v", err)
	}
	if _, _, err = runMutationCommand(t, "uncategorize", " ", "--org", "org-1", "--yes", "--json"); err == nil || !strings.Contains(err.Error(), "at least one transaction ID") {
		t.Fatalf("err = %v", err)
	}
	if len(*sent) != 0 {
		t.Fatalf("a preview or refusal reached the server: %v", *sent)
	}
}

func TestUncategorizeReportsTheServersReason(t *testing.T) {
	uncategorizeServer(t, 200, `{"data":{"uncategorizeTransactions":null},"errors":[{"message":"Could not uncategorize 1 of 2 transactions."},{"message":""}]}`)
	envelope, _, err := runMutationCommand(t, "uncategorize", "t1", "t2", "--org", "org-1", "--yes", "--json")
	var refusal *apierr.GraphQLError
	if !errors.As(err, &refusal) || len(refusal.Messages) != 1 || refusal.Messages[0] != "Could not uncategorize 1 of 2 transactions." {
		t.Fatalf("err = %#v", err)
	}
	if envelope.Status != "error" || !strings.Contains(envelope.Error.Message, "1 of 2") {
		t.Fatalf("envelope = %#v", envelope)
	}
}

func TestUncategorizeNeverReportsAnUnconfirmedChangeAsDone(t *testing.T) {
	for name, reply := range map[string]struct {
		status     int
		body, want string
	}{
		"false":       {200, `{"data":{"uncategorizeTransactions":false}}`, "did not confirm"},
		"no data":     {200, `{}`, "did not confirm"},
		"not json":    {200, `<html>`, "decode GraphQL response"},
		"server down": {500, `{"message":"boom"}`, "500"},
	} {
		t.Run(name, func(t *testing.T) {
			uncategorizeServer(t, reply.status, reply.body)
			envelope, _, err := runMutationCommand(t, "uncategorize", "t1", "--org", "org-1", "--yes", "--json")
			if err == nil || !strings.Contains(err.Error(), reply.want) || envelope.Status != "error" {
				t.Fatalf("err = %v, envelope = %#v", err, envelope)
			}
		})
	}
}
