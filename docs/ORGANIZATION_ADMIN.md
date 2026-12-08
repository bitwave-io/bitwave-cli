# Organization administration

`bitwave org admin` exposes the backend operations used by Bitwave's
Administration navigation. It is intended for organization administrators and
automation. It does not bypass Bitwave scopes, roles, feature flags, or backend
validation.

## Discover the surface

```bash
bitwave org admin capabilities
bitwave org admin capabilities --json
bitwave org admin capabilities --area connections --json
bitwave org admin connections --help
```

The catalog currently covers 100+ operations across:

- organization settings and subsidiaries;
- accounting setup and billing;
- accounting connections, including the complete NetSuite settings surface;
- system jobs and administrative wallet operations;
- users, invitations, roles, SSO, SCIM, and API credentials;
- audit configuration, custom labels, SFTP, and rolled-up JE configuration.

Feature-gated operations are always discoverable. The selected organization's
backend remains the authority on whether a feature and the caller's required
scope are enabled.

## Input and output

Commands use JSON objects because the Admin API contracts include provider-
specific and evolving settings:

```bash
bitwave org admin organization update \
  --data '{"displayTimezone":"America/New_York"}' \
  --dry-run

bitwave org admin organization update \
  --input organization-settings.json \
  --yes
```

`--input -` reads JSON from standard input. `--org` overrides the active
organization, `--query key=value` may be repeated for REST filters, and `--out`
writes the structured response envelope to a file.

All operations produce machine-readable JSON. Writes require `--yes`; every
write can be inspected first with `--dry-run`. Organization and SSO writes load
the current ETag automatically to prevent lost updates.

## NetSuite settings

NetSuite has first-class commands for connection creation, credentials,
account mappings, general settings, custom body/line fields, custom segments,
saved searches, custom records/reference mappings, metadata mappers, and
invoice/bill subsidiary routing:

```bash
bitwave org admin connections netsuite-custom-segments CONNECTION_ID \
  --input netsuite-settings.json \
  --dry-run
```

The backend update matches the UI contract and accepts the complete
`connectionSpecificFields` object. Read the current object with `connections
list`, modify only the intended nested collection, and send the complete object
so unrelated NetSuite settings are retained.

## System jobs

Named commands supply the same job and action identifiers as the Admin UI:

```bash
bitwave org admin system-jobs ignore \
  --data '{"walletId":"WALLET_ID","matchCriteria":{"direction":"Inbound"}}' \
  --dry-run

bitwave org admin system-jobs list --query limit=50
```

Pick the dedicated command for what you want to do:

| Goal | Command |
|---|---|
| Mark transactions synced (reconciled) without sending them to the ERP | `system-jobs mark-reconciled` |
| Undo mark-synced | `system-jobs mark-unreconciled` |
| Sync (send) categorized transactions to the connected ERP (a real sync) | `system-jobs reconcile` |
| Ignore / unignore transactions | `system-jobs ignore` / `system-jobs unignore` |
| Remove categorization | `system-jobs uncategorize` |
| Delete transactions | `system-jobs delete-transactions` |
| Reprice failed, or priced and ready, transactions | `system-jobs reprice-failed` / `system-jobs reprice-ready` |
| Accept or ignore pending Needs Review changes | `system-jobs process-needs-review` |
| Reprocess rollup parents for one wallet | `system-jobs reprocess-rollups` |
| Cancel a running job | `system-jobs cancel JOB_RUN_ID` |
| Re-run a FAILED bulk transaction job as a new run | `system-jobs retry JOB_RUN_ID` |
| Resume a FAILED or CANCELLED rollup reprocessing job from where it stopped | `system-jobs resume JOB_RUN_ID` |

`cancel`, `retry` and `resume` are mutations: they need `--yes`, and
`--dry-run` prints the request. `cancel` asks the job to stop; work already in
flight may finish, so read `cancellationStatus` and repeat only while it is
`cancellationRequested`. `retry` starts a new run with the original parameters
and returns its id. `resume` applies only to jobs whose `canResume` is true: failed or cancelled
rollup reprocessing runs on the Temporal engine.

Dates (`startSEC`, `endSEC`) are calendar days written `YYYY-MM-DD` in the
organization's timezone and cover both whole days. Despite their names they are
not Unix seconds. Omit `walletId` to cover every wallet (except
`reprocess-rollups`, which requires one wallet).

Every system-jobs command validates its payload locally before anything is
sent, and `--dry-run` runs the same checks, so a dry run that fails names the
fields to fix and a dry run that passes has a well-formed payload. A passing dry
run does not prove the backend will accept the job. Fixed commands refuse a
payload that tries to change their `systemJobId` or `action`.

The generic `system-jobs run` requires `systemJobId`, which must be one of
`bulk-transaction` (requires `action`: `delete`, `markReconciled`,
`markUnreconciled`, `uncategorize`, `ignore`, `unignore`, `reconcile`, or
`csvBulkAction` with `dataSourceId`), `delete-wallet` (requires `walletId`),
`reprice-failed-to-price-transactions`,
`reprice-priced-and-ready-to-price-transactions`,
`process-needs-review-transactions` (requires `resolution` and
`transactionState`), or `reprocess-rollup-parent-txns`. A missing or unknown
`systemJobId` is refused locally with the list of valid jobs. A job type
deployed after this CLI release needs a CLI update before `run` accepts it.

## Sync jobs

The `sync-jobs` area reads sync-coordinator jobs, the ones the Sync Manager
page shows: wallet and connection syncs, the rules run, and data feeds. These
commands are read-only.

```bash
bitwave org admin sync-jobs list --query jobsLimit=50
bitwave org admin sync-jobs runs JOB_ID --query limit=10
bitwave org admin sync-jobs run JOB_ID RUN_ID
```

`--query key=value` passes sync-coordinator's list filters through unchanged.
For the standard rules run, `bitwave rule run-status` is the shorter path.
Invoking, cancelling and scheduling sync jobs are not in the CLI yet.

## Safety and credentials

- Authentication comes from the normal Bitwave CLI session or `--token`.
- Secrets supplied in JSON are sent only to fixed Bitwave service hosts.
- Relative endpoint construction prevents forwarding a Bitwave token to an
  arbitrary host.
- Dry-run output reports request size and decoded JSON. Treat previews that
  contain credentials as sensitive.
