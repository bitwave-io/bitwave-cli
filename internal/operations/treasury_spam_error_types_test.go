package operations

import (
	"bytes"
	"errors"
	"testing"

	op "github.com/bitwave-io/bitwave-cli/internal/operation"
)

// Hosted callers show only typed errors (ValidationError,
// ConfirmationRequiredError) to users; any other error is opaque. Treasury and
// spam must refuse with the same types as the rest of the CLI.

func TestTreasuryWritesRefuseWithConfirmationRequired(t *testing.T) {
	f := newFakeTreasury(t)
	_, err := f.run(t, newTreasuryMonitorCreateCmd(), "", "--wallet", "w-9", "--currency-id", "42", "--approaching", "10", "--breaching", "5", "--json")
	var confirm *op.ConfirmationRequiredError
	if !errors.As(err, &confirm) {
		t.Fatalf("create without --yes: err = %T %v, want ConfirmationRequiredError", err, err)
	}
	f.expectNoRequests(t)
	_, err = f.run(t, newTreasuryMonitorReevaluateCmd(), "", "mon-dynamic", "--json")
	if !errors.As(err, &confirm) {
		t.Fatalf("reevaluate without --yes: err = %T %v, want ConfirmationRequiredError", err, err)
	}
}

func TestTreasuryBadFlagsAreValidationErrors(t *testing.T) {
	f := newFakeTreasury(t)
	_, err := f.run(t, newTreasuryMonitorCreateCmd(), "", "--wallet", "w-9", "--currency-id", "42", "--approaching", "5", "--breaching", "10", "--dry-run", "--json")
	var invalid *op.ValidationError
	if !errors.As(err, &invalid) {
		t.Fatalf("mis-ordered thresholds: err = %T %v, want ValidationError", err, err)
	}
	f.expectNoRequests(t)
}

func TestSpamRefusalsAndBadFlagsUseTypedErrors(t *testing.T) {
	fake := &spamOverrideFake{}
	server := fake.serve(t)
	var out bytes.Buffer
	err := runTransactionSpamAnalyze(fake.call(t, server, &out), "org-1", []string{"SPAM"}, 1, 100, 100, 0.5, false, &transactionMutationFlags{})
	var confirm *op.ConfirmationRequiredError
	if !errors.As(err, &confirm) {
		t.Fatalf("bulk-ignore without --yes: err = %T %v, want ConfirmationRequiredError", err, err)
	}
	if len(fake.bulkIgnoredIDs) != 0 {
		t.Fatalf("ignored %#v without --yes", fake.bulkIgnoredIDs)
	}
	var invalid *op.ValidationError
	if err := validateSpamOptions(0, 0.5); !errors.As(err, &invalid) {
		t.Fatalf("--concurrency 0: err = %T %v, want ValidationError", err, err)
	}
}
