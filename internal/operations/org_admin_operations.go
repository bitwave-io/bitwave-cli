package operations

import (
	"net/http"

	"github.com/bitwave-io/bitwave-cli/internal/orgreports"
)

func adminRESTOperation(area, name, use, short, method, path string) adminOperation {
	return adminOperation{Area: area, Name: name, Use: use, Short: short, Protocol: adminREST, Service: orgreports.APIServiceCore, Method: method, Path: path}
}

func adminCommandOperation(area, name, use, short, command string, args ...string) adminOperation {
	return adminOperation{Area: area, Name: name, Use: use, Short: short, Protocol: adminREST, Service: orgreports.APIServiceApp, Method: http.MethodPost, Path: "/v3/orgs/{org}/commands/" + command, Command: command, ArgumentNames: args}
}

func withInput(operation adminOperation) adminOperation {
	operation.InputRequired = true
	return operation
}
func withETag(operation adminOperation) adminOperation { operation.AutoETag = true; return operation }
func withFeature(operation adminOperation, flag string) adminOperation {
	operation.FeatureFlag = flag
	return operation
}
func withService(operation adminOperation, service string) adminOperation {
	operation.Service = service
	return operation
}
func withDefaults(operation adminOperation, defaults map[string]any) adminOperation {
	operation.Defaults = defaults
	return operation
}
func withQuery(operation adminOperation, query ...string) adminOperation {
	operation.DefaultQuery = query
	return operation
}
func withNotes(operation adminOperation, notes string) adminOperation {
	operation.Notes = notes
	return operation
}

func adminOperations() []adminOperation {
	operations := []adminOperation{
		// Organization
		adminRESTOperation("organization", "organization-get", "get", "Get organization settings and the current ETag", http.MethodGet, "/v3/orgs/{org}"),
		withETag(withInput(adminRESTOperation("organization", "organization-update", "update", "Update name, fee handling, display timezone, or engine version", http.MethodPatch, "/v3/orgs/{org}/settings/admin"))),

		// Subsidiaries / organization structure
		adminRESTOperation("subsidiaries", "subsidiaries-list", "list", "List the complete organization hierarchy, including deleted entities", http.MethodGet, "/v3/orgs/{org}/structure"),
		withInput(adminRESTOperation("subsidiaries", "subsidiary-create", "create", "Create a subsidiary or other organization-structure entity", http.MethodPost, "/v3/orgs/{org}/structure")),
		adminRESTOperation("subsidiaries", "subsidiary-get", "get ENTITY_ID", "Get one organization-structure entity", http.MethodGet, "/v3/orgs/{org}/structure/{entityId}"),
		withInput(adminRESTOperation("subsidiaries", "subsidiary-update", "update ENTITY_ID", "Update a subsidiary, mappings, currency, accounts, or metadata", http.MethodPatch, "/v3/orgs/{org}/structure/{entityId}")),
		withInput(adminRESTOperation("subsidiaries", "subsidiary-move", "move ENTITY_ID", "Move an entity within the organization hierarchy", http.MethodPut, "/v3/orgs/{org}/structure/{entityId}:move")),
		withInput(adminRESTOperation("subsidiaries", "subsidiary-delete", "delete ENTITY_ID", "Soft-delete an organization-structure entity", http.MethodPatch, "/v3/orgs/{org}/structure/{entityId}")),
		withInput(adminRESTOperation("subsidiaries", "subsidiary-restore", "restore ENTITY_ID", "Restore a soft-deleted organization-structure entity", http.MethodPatch, "/v3/orgs/{org}/structure/{entityId}")),

		// Accounting setup
		adminCommandOperation("accounting-setup", "accounting-setup-get", "get", "Read organization accounting defaults", cmdAccountingSetupGet),
		withInput(adminCommandOperation("accounting-setup", "accounting-setup-update", "update", "Update inference, collapsing, reconciliation, network, AR, AP, and fee defaults", cmdAccountingSetupUpdate)),

		// Billing and credits
		withService(adminRESTOperation("billing", "billing-transaction-usage", "transaction-usage", "Get daily transaction usage for a year range", http.MethodGet, "/v3/orgs/{org}/usage/transaction-counts"), orgreports.APIServicePlatform),
		withFeature(withService(adminRESTOperation("billing", "billing-credits-usage", "credits-usage", "Get credit balance, grants, top-ups, and dimension spend", http.MethodGet, "/v3/orgs/{org}/usage/credits"), orgreports.APIServicePlatform), "billing-credits"),
		withFeature(withService(withInput(adminRESTOperation("billing", "billing-credits-checkout", "credits-checkout", "Create a checkout session to purchase credits", http.MethodPost, "/v3/orgs/{org}/credits/checkout")), orgreports.APIServicePlatform), "billing-credits"),
		withFeature(withService(withInput(adminRESTOperation("billing", "billing-payment-method", "payment-method", "Create a billing-card setup session", http.MethodPost, "/v3/orgs/{org}/credits/payment-method")), orgreports.APIServicePlatform), "billing-credits"),
		withFeature(withService(withInput(adminRESTOperation("billing", "billing-auto-top-up", "auto-top-up", "Update automatic credit top-up settings", http.MethodPut, "/v3/orgs/{org}/credits/auto-top-up")), orgreports.APIServicePlatform), "billing-credits"),

		// Accounting connections, including provider-specific settings.
		adminCommandOperation("connections", "connections-list", "list", "List accounting connections with complete provider settings and sync status", cmdConnectionsList),
		withInput(adminCommandOperation("connections", "connection-create", "create", "Create any UI-supported accounting connection", cmdConnectionCreate)),
		withInput(adminCommandOperation("connections", "connection-setup", "setup CONNECTION_ID", "Finish or edit default holding and fee account setup", cmdConnectionSetup, "connectionId")),
		adminCommandOperation("connections", "connection-sync", "sync CONNECTION_ID", "Start an accounting connection sync", cmdConnectionSync, "connectionId"),
		adminCommandOperation("connections", "connection-disconnect", "disconnect CONNECTION_ID", "Disconnect QuickBooks or Xero", cmdConnectionDisconnect, "connectionId"),
		adminCommandOperation("connections", "connection-reconnect", "reconnect CONNECTION_ID", "Reconnect a disabled OAuth accounting connection", cmdConnectionReconnect, "connectionId"),
		withInput(adminCommandOperation("connections", "connection-update", "update CONNECTION_ID", "Update default state, name, setup, disabled state, skip steps, or provider settings", cmdConnectionUpdate, "connectionId")),
		withInput(adminCommandOperation("connections", "netsuite-create", "netsuite-create", "Create a NetSuite connection with credentials and account mappings", cmdConnectionCreate)),
		withInput(adminCommandOperation("connections", "netsuite-update-settings", "netsuite-update-settings CONNECTION_ID", "Update every nested NetSuite setting", cmdConnectionUpdate, "connectionId")),
		withInput(adminCommandOperation("connections", "netsuite-update-credentials", "netsuite-update-credentials CONNECTION_ID", "Replace NetSuite consumer and token credentials", cmdUpdateConnectionCredentials, "connectionId")),
		withInput(withNotes(adminCommandOperation("connections", "netsuite-custom-segments", "netsuite-custom-segments CONNECTION_ID", "Create, replace, or remove NetSuite custom segment definitions", cmdConnectionUpdate, "connectionId"), "Supply the complete connectionSpecificFields object; use connections list first so unrelated NetSuite settings are preserved.")),
		withInput(adminCommandOperation("connections", "netsuite-custom-fields", "netsuite-custom-fields CONNECTION_ID", "Manage NetSuite custom body and line fields", cmdConnectionUpdate, "connectionId")),
		withInput(adminCommandOperation("connections", "netsuite-saved-searches", "netsuite-saved-searches CONNECTION_ID", "Manage NetSuite bill, invoice, vendor, and customer saved searches", cmdConnectionUpdate, "connectionId")),
		withInput(adminCommandOperation("connections", "netsuite-custom-records", "netsuite-custom-records CONNECTION_ID", "Manage NetSuite custom records and reference mappings", cmdConnectionUpdate, "connectionId")),
		withInput(adminCommandOperation("connections", "netsuite-metadata-mappers", "netsuite-metadata-mappers CONNECTION_ID", "Manage NetSuite metadata mappers and accessors", cmdConnectionUpdate, "connectionId")),
		withInput(adminCommandOperation("connections", "netsuite-subsidiary-routing", "netsuite-subsidiary-routing CONNECTION_ID", "Manage invoice and bill subsidiary routing", cmdConnectionUpdate, "connectionId")),

		// System jobs
		adminCommandOperation("system-jobs", "system-job-cancel", "cancel JOB_ID", "Cancel a running system job; in-flight work may finish. Check cancellationStatus: repeat only while it is cancellationRequested; alreadyFinished and cancelled are final", cmdSystemJobCancel, "jobRunId"),
		adminCommandOperation("system-jobs", "system-job-retry", "retry JOB_RUN_ID", "Re-run a FAILED bulk transaction system job with its original parameters as a new run; returns the new job run id", cmdSystemJobRetry, "jobRunId"),
		adminCommandOperation("system-jobs", "system-job-resume", "resume JOB_RUN_ID", "Resume a FAILED or CANCELLED rollup reprocessing job from the step where it stopped, keeping earlier steps' work (only jobs whose canResume is true)", cmdSystemJobResume, "jobRunId"),
		adminCommandOperation("system-jobs", "system-jobs-list", "list", "List and paginate system jobs with status, parameters, timing, and errors", cmdSystemJobsList),
		withLong(withInput(adminCommandOperation("system-jobs", "system-job-run", "run", "Run a system job chosen by systemJobId (prefer the dedicated commands)", cmdSystemJobRun)), systemJobRunLong()),
		bulkTransactionCommand("system-job-delete-transactions", "delete-transactions", "delete", "Delete matching transactions"),
		bulkTransactionCommand("system-job-ignore", "ignore", "ignore", "Ignore matching transactions"),
		bulkTransactionCommand("system-job-unignore", "unignore", "unignore", "Unignore matching transactions"),
		bulkTransactionCommand("system-job-reconcile", "reconcile", "reconcile", "Sync (send) categorized transactions to the connected ERP — this is a real sync"),
		bulkTransactionCommand("system-job-mark-reconciled", "mark-reconciled", "markReconciled", "Mark transactions as synced (reconciled) without sending them to the ERP"),
		bulkTransactionCommand("system-job-mark-unreconciled", "mark-unreconciled", "markUnreconciled", "Undo mark-synced: mark transactions unreconciled again"),
		bulkTransactionCommand("system-job-uncategorize", "uncategorize", "uncategorize", "Remove categorization from matching transactions"),
		withLong(withJobContract(withDefaults(adminCommandOperation("system-jobs", "system-job-reprice-failed", "reprice-failed", "Reprice transactions that failed to price", cmdSystemJobRun), map[string]any{"systemJobId": repriceFailedSystemJobID, "action": "repriceFailedToPriceTransactions"})), repriceLong("Reprice transactions that failed to price.", "reprice-failed")),
		withLong(withJobContract(withDefaults(adminCommandOperation("system-jobs", "system-job-reprice-ready", "reprice-ready", "Reprice transactions that are priced or ready to price", cmdSystemJobRun), map[string]any{"systemJobId": repriceReadySystemJobID, "action": "repricePricedAndReadyToPriceTransactions"})), repriceLong("Reprice transactions that are already priced or ready to price.", "reprice-ready")),
		withLong(withJobContract(withDefaults(adminCommandOperation("system-jobs", "system-job-process-needs-review", "process-needs-review", "Accept or ignore pending Needs Review changes", cmdSystemJobRun), map[string]any{"systemJobId": processNeedsReviewSystemJobID, "action": "processNeedsReviewTransactions", "resolution": "accept", "transactionState": "open-needs-review"})), processNeedsReviewLong()),
		withLong(withJobContract(withInput(withDefaults(adminCommandOperation("system-jobs", "system-job-reprocess-rollups", "reprocess-rollups", "Reprocess rollup-parent transactions for one wallet and date range", cmdSystemJobRun), map[string]any{"systemJobId": rollupSystemJobID, "action": "reprocessRollupParentTxns", "processNewTxns": true, "updateChildrenForExistingParent": false}))), reprocessRollupsLong()),
		withInput(adminCommandOperation("system-jobs", "system-job-csv-categorize", "csv-categorize", "Start a previously uploaded categorization import", cmdRunImport)),

		// Sync-coordinator jobs (wallet and connection syncs, rules runs, feeds): read-only status
		withNotes(adminRESTOperation("sync-jobs", "sync-jobs-list", "list", "List the organization's sync-coordinator jobs with their latest run", http.MethodGet, "/v3/orgs/{org}/jobs"), "Filter with --query, e.g. walletId=ID, connectionId=ID, jobType=rules, status=failed, nestedRunsPerJobLimit=N, jobsLimit=N."),
		withNotes(adminRESTOperation("sync-jobs", "sync-job-runs", "runs JOB_ID", "List one job's runs with status, timing and status message", http.MethodGet, "/v3/orgs/{org}/jobs/{jobId}/runs"), "Use --query limit=N to bound the result. The rules run's job id is ORG_ID.rules-workflow."),
		adminRESTOperation("sync-jobs", "sync-job-run-get", "run JOB_ID RUN_ID", "Get one job run's status, timing, error and statistics", http.MethodGet, "/v3/orgs/{org}/jobs/{jobId}/runs/{runId}"),

		// Wallet administration
		adminCommandOperation("wallets", "admin-wallets-list", "list", "List wallets and their administrative settings", cmdWalletsList),
		adminCommandOperation("wallets", "wallet-balance-checks", "balance-checks", "List reconciliation state for every wallet", cmdWalletBalanceChecks),
		withService(adminRESTOperation("wallets", "wallet-balance-check-history", "balance-check-history WALLET_ID", "Get one wallet's balance-check history", http.MethodGet, "/orgs/{org}/wallets/{walletId}/balance-check-history"), orgreports.APIServicePlatform),
		withInput(adminCommandOperation("wallets", "admin-wallet-update", "update WALLET_ID", "Update wallet name, defaults, mappings, roles, flags, or sync settings", cmdWalletUpdate, "walletId")),
		withService(withInput(adminRESTOperation("wallets", "admin-wallet-sync-settings", "sync-settings WALLET_ID", "Enable or disable user-controlled wallet syncing", http.MethodPatch, "/orgs/{org}/wallets/{walletId}")), orgreports.APIServicePlatform),
		withDefaults(adminCommandOperation("wallets", "admin-wallet-delete", "delete WALLET_ID", "Delete a wallet and its transactions through the Admin workflow", cmdSystemJobRun, "walletId"), map[string]any{"systemJobId": "delete-wallet"}),

		// Users and invitations
		adminRESTOperation("users", "users-list", "list", "List organization users with aggregated roles and identities", http.MethodGet, "/v3/orgs/{org}/principals/aggregated"),
		adminRESTOperation("users", "user-get", "get USER_ID", "Get one organization principal", http.MethodGet, "/v3/orgs/{org}/principals/{userId}"),
		withInput(adminCommandOperation("users", "user-invite", "invite", "Invite a standard organization user", cmdInviteUser)),
		withInput(adminRESTOperation("users", "user-provision-saml", "provision-saml", "Provision a SAML user without an invitation", http.MethodPost, "/v2/orgs/{org}/users/provision-saml")),
		withInput(adminCommandOperation("users", "user-update", "update USER_ID", "Update a user's organization role and asserted identity", cmdUpdateOrgUser, "userId")),
		adminCommandOperation("users", "user-remove", "remove USER_ID", "Revoke a user's organization access", cmdRemoveOrgUser, "userId"),
		adminCommandOperation("users", "invitations-list", "invitations", "List outstanding organization invitations", cmdInvitationsList),
		adminCommandOperation("users", "invitation-cancel", "cancel-invitation INVITATION_ID", "Cancel an outstanding invitation", cmdCancelInvitation, "inviteId"),

		// Roles
		withFeature(adminRESTOperation("roles", "roles-list", "list", "List organization roles and permissions", http.MethodGet, "/v3/orgs/{org}/roles"), "advanced-rbac"),
		withFeature(adminRESTOperation("roles", "role-get", "get ROLE_ID", "Get one organization role", http.MethodGet, "/v3/orgs/{org}/roles/{roleId}"), "advanced-rbac"),
		withFeature(withInput(adminRESTOperation("roles", "role-create", "create", "Create an organization role", http.MethodPost, "/v3/orgs/{org}/roles")), "advanced-rbac"),
		withFeature(withInput(adminRESTOperation("roles", "role-update", "update ROLE_ID", "Update an organization role and scopes", http.MethodPatch, "/v3/orgs/{org}/roles/{roleId}")), "advanced-rbac"),

		// SSO and SCIM
		adminRESTOperation("sso", "sso-get", "get", "Get SAML SSO settings and service-provider mode", http.MethodGet, "/v3/orgs/{org}"),
		withETag(withInput(adminRESTOperation("sso", "sso-update", "update", "Enable or update SAML IdP settings, endpoint mode, and default role", http.MethodPatch, "/v3/orgs/{org}/settings/sso"))),
		withFeature(adminRESTOperation("scim", "scim-status", "status", "Show SCIM provisioning URL and token status", http.MethodGet, "/v3/orgs/{org}"), "scim"),
		withFeature(withETag(adminRESTOperation("scim", "scim-generate", "generate", "Generate or regenerate the one-time SCIM token", http.MethodPost, "/v3/orgs/{org}/tokens/scim")), "scim"),
		withFeature(withETag(adminRESTOperation("scim", "scim-disable", "disable", "Disable the organization's SCIM token", http.MethodDelete, "/v3/orgs/{org}/tokens/scim")), "scim"),

		// API credentials
		adminCommandOperation("api-keys", "api-keys-list", "list", "List organization API client IDs and permissions", cmdAPIKeysList),
		withInput(adminCommandOperation("api-keys", "api-key-create", "create", "Create an API key and return its secret once", cmdAPIKeyCreate)),
		adminCommandOperation("api-keys", "api-key-delete", "delete CLIENT_ID", "Delete an organization API key", cmdAPIKeyDelete, "clientId"),

		// Audit configuration
		withFeature(adminRESTOperation("audit-config", "audit-config-get", "get", "Get audit categories and ignored actors", http.MethodGet, "/v3/orgs/{org}/audit-config"), "audit-log"),
		withFeature(adminRESTOperation("audit-config", "audit-config-initialize", "initialize", "Initialize the organization's audit configuration", http.MethodPost, "/v3/orgs/{org}/audit-config"), "audit-log"),
		withFeature(withInput(adminRESTOperation("audit-config", "audit-category-update", "category-update CATEGORY_PATH", "Enable or disable an audit category", http.MethodPut, "/v3/orgs/{org}/audit-config/categories/{categoryPath}")), "audit-log"),
		withFeature(adminRESTOperation("audit-config", "audit-deliveries-list", "delivery-list", "List audit delivery mechanisms", http.MethodGet, "/v3/orgs/{org}/audit-config/delivery-mechanisms"), "audit-log"),
		withFeature(withInput(adminRESTOperation("audit-config", "audit-delivery-create", "delivery-create", "Create a Pub/Sub pull or push delivery mechanism", http.MethodPost, "/v3/orgs/{org}/audit-config/delivery-mechanisms")), "audit-log"),
		withFeature(withInput(adminRESTOperation("audit-config", "audit-pull-update", "pull-update MECHANISM_ID", "Update or retry a Pub/Sub pull delivery mechanism", http.MethodPut, "/v3/orgs/{org}/audit-config/delivery-mechanisms/pubsub-pull/{mechanismId}")), "audit-log"),
		withFeature(withInput(adminRESTOperation("audit-config", "audit-push-update", "push-update MECHANISM_ID", "Update or retry a Pub/Sub push delivery mechanism", http.MethodPut, "/v3/orgs/{org}/audit-config/delivery-mechanisms/pubsub-push/{mechanismId}")), "audit-log"),
		withFeature(adminRESTOperation("audit-config", "audit-delivery-delete", "delivery-delete MECHANISM_ID", "Delete an audit delivery mechanism", http.MethodDelete, "/v3/orgs/{org}/audit-config/delivery-mechanisms/{mechanismId}"), "audit-log"),
		withFeature(adminRESTOperation("audit-config", "audit-delivery-status", "delivery-status MECHANISM_ID", "Get delivery provisioning or teardown status", http.MethodGet, "/v3/orgs/{org}/audit-config/delivery-mechanisms/{mechanismId}/provisioning-status"), "audit-log"),
		withFeature(withInput(adminRESTOperation("audit-config", "audit-ignore-actor", "ignore-actor", "Exclude an actor from organization audit logging", http.MethodPost, "/v3/orgs/{org}/audit-config/ignored-actors")), "audit-log"),
		withFeature(adminRESTOperation("audit-config", "audit-unignore-actor", "unignore-actor PRINCIPAL_ID", "Remove an actor from the audit ignore list", http.MethodDelete, "/v3/orgs/{org}/audit-config/ignored-actors/{principalId}"), "audit-log"),

		// Custom labels
		withFeature(adminRESTOperation("custom-labels", "custom-labels-list", "list", "List and filter custom label definitions", http.MethodGet, "/orgs/{org}/labels"), "custom-labels"),
		withFeature(adminRESTOperation("custom-labels", "custom-label-slug-templates", "slug-templates", "List slug-enabled label templates", http.MethodGet, "/orgs/{org}/labels/slug-templates"), "custom-labels"),
		withFeature(withInput(adminRESTOperation("custom-labels", "custom-label-create", "create", "Create a custom label definition", http.MethodPost, "/orgs/{org}/labels")), "custom-labels"),
		withFeature(withInput(adminRESTOperation("custom-labels", "custom-label-update", "update LABEL_ID", "Update a custom label description or enabled state", http.MethodPatch, "/orgs/{org}/labels/{labelId}")), "custom-labels"),
		withFeature(adminRESTOperation("custom-labels", "custom-label-delete", "delete LABEL_ID", "Delete a non-reserved custom label", http.MethodDelete, "/orgs/{org}/labels/{labelId}"), "custom-labels"),

		// SFTP
		withFeature(withQuery(adminRESTOperation("sftp", "sftp-connections-list", "connections", "List SFTP connections", http.MethodGet, "/orgs/{org}/connections"), "type=sftp", "overrideCache=true"), "sftp-connections"),
		withFeature(adminRESTOperation("sftp", "sftp-connection-get", "connection CONNECTION_ID", "Get one SFTP connection", http.MethodGet, "/orgs/{org}/connections/{connectionId}"), "sftp-connections"),
		withFeature(withInput(adminRESTOperation("sftp", "sftp-connection-test", "connection-test", "Test SFTP credentials before saving", http.MethodPost, "/orgs/{org}/connections/validate")), "sftp-connections"),
		withFeature(withInput(adminRESTOperation("sftp", "sftp-connection-create", "connection-create", "Create an SFTP connection", http.MethodPost, "/orgs/{org}/connections")), "sftp-connections"),
		withFeature(withInput(adminRESTOperation("sftp", "sftp-credentials-rotate", "credentials-rotate CONNECTION_ID", "Rotate SFTP credentials", http.MethodPost, "/orgs/{org}/connections/{connectionId}/credentials")), "sftp-connections"),
		withFeature(adminRESTOperation("sftp", "sftp-paths-list", "paths", "List SFTP report paths", http.MethodGet, "/orgs/{org}/sftp-paths"), "sftp-connections"),
		withFeature(adminRESTOperation("sftp", "sftp-path-get", "path PATH_ID", "Get one SFTP path", http.MethodGet, "/orgs/{org}/sftp-paths/{pathId}"), "sftp-connections"),
		withFeature(withInput(adminRESTOperation("sftp", "sftp-path-test", "path-test", "Test SFTP path reachability and push permissions", http.MethodPost, "/orgs/{org}/sftp-paths/test")), "sftp-connections"),
		withFeature(withInput(adminRESTOperation("sftp", "sftp-path-create", "path-create", "Create an SFTP report path", http.MethodPost, "/orgs/{org}/sftp-paths")), "sftp-connections"),
		withFeature(withInput(adminRESTOperation("sftp", "sftp-path-update", "path-update PATH_ID", "Update an SFTP report path", http.MethodPatch, "/orgs/{org}/sftp-paths/{pathId}")), "sftp-connections"),
		withFeature(adminRESTOperation("sftp", "sftp-path-delete", "path-delete PATH_ID", "Delete an SFTP report path", http.MethodDelete, "/orgs/{org}/sftp-paths/{pathId}"), "sftp-connections"),

		// Rolled-up journal entry configuration
		withFeature(adminRESTOperation("rolled-up-je", "rolled-up-je-list", "list", "List rolled-up journal-entry configurations", http.MethodGet, "/orgs/{org}/rolled-up-je-configurations"), "rolled-up-actions-je-sync"),
		withFeature(adminRESTOperation("rolled-up-je", "rolled-up-je-get", "get CONFIG_ID", "Get a complete rolled-up JE configuration", http.MethodGet, "/orgs/{org}/rolled-up-je-configurations/{configId}"), "rolled-up-actions-je-sync"),
		withFeature(withInput(adminRESTOperation("rolled-up-je", "rolled-up-je-create", "create", "Create a rolled-up JE configuration with advanced overrides", http.MethodPost, "/orgs/{org}/rolled-up-je-configurations")), "rolled-up-actions-je-sync"),
		withFeature(withInput(adminRESTOperation("rolled-up-je", "rolled-up-je-update", "update CONFIG_ID", "Update a rolled-up JE configuration", http.MethodPatch, "/orgs/{org}/rolled-up-je-configurations/{configId}")), "rolled-up-actions-je-sync"),
	}

	// Bind REST path arguments after construction. Keeping names beside paths
	// makes path escaping deterministic and prevents accidental arbitrary URLs.
	for index := range operations {
		if operations[index].Command != "" {
			continue
		}
		operations[index].ArgumentNames = pathArgumentNames(operations[index].Path)
	}
	return operations
}

func bulkTransactionDefaults(action string) map[string]any {
	return map[string]any{
		"systemJobId":                  "bulk-transaction",
		"action":                       action,
		"transactionType":              "all",
		"allowReconciledModification":  false,
		"allowCategorizedModification": false,
	}
}

func pathArgumentNames(path string) []string {
	known := []string{"entityId", "walletId", "userId", "roleId", "categoryPath", "mechanismId", "principalId", "labelId", "connectionId", "pathId", "configId", "jobId", "runId"}
	result := make([]string, 0)
	for _, name := range known {
		if containsPathPlaceholder(path, name) {
			result = append(result, name)
		}
	}
	return result
}

func containsPathPlaceholder(path, name string) bool {
	return len(path) > 0 && stringContains(path, "{"+name+"}")
}
func stringContains(value, part string) bool {
	for index := 0; index+len(part) <= len(value); index++ {
		if value[index:index+len(part)] == part {
			return true
		}
	}
	return false
}

const cmdAccountingSetupGet = "cli-accounting-setup-get"
const cmdAccountingSetupUpdate = "cli-accounting-setup-update"
const cmdConnectionsList = "cli-connections-list"
const cmdConnectionCreate = "cli-connection-create"
const cmdConnectionSetup = "cli-connection-setup"
const cmdConnectionSync = "cli-connection-sync"
const cmdConnectionDisconnect = "cli-connection-disconnect"
const cmdConnectionReconnect = "cli-connection-reconnect"
const cmdConnectionUpdate = "cli-connection-update"
const cmdUpdateConnectionCredentials = "cli-update-connection-credentials"
const cmdSystemJobsList = "cli-system-jobs-list"
const cmdSystemJobRun = "cli-system-job-run"
const cmdRunImport = "cli-run-import"
const cmdWalletsList = "cli-wallets-list"
const cmdWalletBalanceChecks = "cli-wallet-balance-checks"
const cmdWalletUpdate = "cli-wallet-update"
const cmdInviteUser = "cli-invite-user"
const cmdUpdateOrgUser = "cli-update-org-user"
const cmdRemoveOrgUser = "cli-remove-org-user"
const cmdInvitationsList = "cli-invitations-list"

// cmdCancelInvitation revokes a pending invitation as an admin of the path organization.
// revokeInvitation is org-scoped (users:create on orgId) and refuses an invite of another
// organization. declineInvitation, used before, is the invitee's own decline: it reports true even
// when nothing was revoked, so a wrong id or a missing permission looked like success.
const cmdCancelInvitation = "cli-cancel-invitation"
const cmdAPIKeysList = "cli-api-keys-list"
const cmdAPIKeyCreate = "cli-api-key-create"
const cmdAPIKeyDelete = "cli-api-key-delete"

const cmdSystemJobRetry = "cli-system-job-retry"
const cmdSystemJobResume = "cli-system-job-resume"
const cmdSystemJobCancel = "cli-system-job-cancel"

// POST is used for both reads and writes. New commands require confirmation
// unless explicitly listed here as reads.
func readOnlyAdminCommand(command string) bool {
	switch command {
	case cmdAccountingSetupGet,
		cmdConnectionsList,
		cmdSystemJobsList,
		cmdWalletsList,
		cmdWalletBalanceChecks,
		cmdInvitationsList,
		cmdAPIKeysList,
		cmdPricingAvailableTokens,
		cmdHistoricPrices,
		cmdPricingRulesList,
		cmdDefaultPricingRule,
		cmdInventoriesList,
		cmdInventoryGroupsList:
		return true
	default:
		return false
	}
}
