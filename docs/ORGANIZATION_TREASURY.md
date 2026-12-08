# Organization treasury monitoring

`bitwave treasury` manages Bitwave Treasury monitoring for the active
organization: wallet balance threshold monitors, the alerts they fire, alert
delivery channels, and the analytics query templates behind dynamic
thresholds. It calls the same backend operations as the Treasury pages of the
web application.

## Commands

| Command | Endpoint (all under `https://api.bitwave.io`) |
|---|---|
| `bitwave treasury monitors list` | `GET /v3/orgs/{org}/monitoring-configs` |
| `bitwave treasury monitors get MONITOR_ID` | `GET /v3/orgs/{org}/monitoring-configs/{id}` |
| `bitwave treasury monitors create ...` | `POST /v3/orgs/{org}/monitoring-configs` |
| `bitwave treasury monitors update MONITOR_ID ...` | `PUT /v3/orgs/{org}/monitoring-configs/{id}` |
| `bitwave treasury monitors delete MONITOR_ID` | `DELETE /v3/orgs/{org}/monitoring-configs/{id}` |
| `bitwave treasury monitors history MONITOR_ID [--days N]` | `GET /v3/orgs/{org}/monitoring-configs/{id}/balance-history?days=N` |
| `bitwave treasury monitors reevaluate [MONITOR_ID...] [--all]` | `GET` then `PUT /v3/orgs/{org}/monitoring-configs/{id}` with body `{}` (see below) |
| `bitwave treasury alerts list [--status S] [--tier T]` | `GET /v3/orgs/{org}/alerts?status=&tier=` |
| `bitwave treasury alerts ack ALERT_ID` | `POST /v3/orgs/{org}/alerts/{id}/acknowledge` |
| `bitwave treasury channels get` | `GET /v3/orgs/{org}/alert-channels` |
| `bitwave treasury channels set ...` | `PUT /v3/orgs/{org}/alert-channels` |
| `bitwave treasury channels test [--group ID]` | `POST /v3/orgs/{org}/alert-channels/test` |
| `bitwave treasury templates list [--tag T] [--all]` | `GET /v3/orgs/{org}/analytics/templates?tags=treasury` |
| `bitwave treasury templates get TEMPLATE_ID` | `GET /v3/orgs/{org}/analytics/templates/{id}` |
| `bitwave treasury templates execute TEMPLATE_ID` | `POST /v3/orgs/{org}/analytics/queries/execute` |

`monitor`, `alert`, `channel`, and `template` are accepted as aliases; `alerts
acknowledge` and `templates run` are aliases too. Monitor, alert, and channel
routes are served by treasury-svc; template routes by analytics-query-svc.
Both are reached through the core API gateway, so `--org` and authentication
work as for every other organization command.

List commands print a table by default and a `{"schemaVersion":"1", ...}`
envelope with `--json`. `get` commands print the backend object as JSON.

Permissions are the org-scoped `treasury-monitoring` scopes: `read` for reads,
`create`/`update`/`delete` for monitor writes, and `update` for alert
acknowledgement, channel changes, and channel tests.

## Writes

Every write supports `--dry-run`, which prints the exact method, URL, and JSON
body without sending anything, and requires `--yes` to execute. With `--json`,
successes and failures use the standard mutation envelope (`status`,
`operation`, `organization`, `request`, `result` or `error`).

```bash
bitwave treasury monitors create --wallet WALLET_ID --wallet-name "Ops ETH" \
  --network eth --address 0xabc... --currency-id 10 \
  --approaching 5 --breaching 2 --dry-run --json
bitwave treasury monitors create ... --yes --json
```

## Monitors

A monitor watches one wallet currency, identified by `--currency-id` and
`--currency-type` (`Coin`, the default, or `Fiat`) the same way the balance
stream keys balances. The CLI does not resolve tickers or wallet metadata:
pass `--wallet-name`, `--network`, and `--address` (as shown by
`bitwave org wallets list`) so alerts display them. treasury-svc rejects a
create (HTTP 400) when the wallet, or the `--alert-group`, is not in the
organization.

A monitor has a direction (`--direction`):

- **MINIMUM** (the default): alerts when the balance runs low, at or below a
  STATIC threshold.
- **MAXIMUM**: alerts when the balance runs high, at or above a STATIC
  threshold (for example too much value held in a hot wallet).

Each tier (`approaching`, `breaching`) is one of:

- **STATIC**: `--approaching VALUE`. On a MINIMUM monitor it fires when
  `$balance <= VALUE`, on a MAXIMUM monitor when `$balance >= VALUE`.
  `--<tier>-basis` sets what VALUE measures: `QUANTITY` (units of the
  monitored currency, the default) or `FMV` (fair market value, compared as
  `$fmv <= VALUE` or `$fmv >= VALUE`). FMV is valued in `--fmv-fiat-id`, or the
  organization's base currency when omitted.
- **DYNAMIC**: any of `--<tier>-template`, `--<tier>-predicate`, or
  `--<tier>-param` makes the tier dynamic. The predicate references the
  template's output columns, `$balance`, and `$fmv`/`$price`, for example
  `'$balance < $total_earned * 0.702'`, and states its own comparison, so the
  direction does not change it. The FMV basis does not apply to a DYNAMIC tier;
  reference `$fmv` in the predicate instead. `--<tier>` then sets the optional
  seed/display value (default 0).

`--check-interval-minutes` sets how often the scheduled check evaluates the
monitor: a multiple of 5 from 5 to 1440. Omitted (or 0) uses the service
default of 10 minutes. A balance change still evaluates the monitor at once.

`--alert-group GROUP_ID` names the org group told about the monitor's alerts
(bell notice, task, and email to its members). A monitor without one routes
its alerts to the organization's default alert group (the GROUP channel, see
below), if set.

`--<tier>-param key=value` is repeatable. A value that is a JSON literal keeps
its JSON type (`limit=10` sends a number, `flag=true` a boolean,
`code="10"` a string); anything else is sent as a string.

Client-side validation mirrors treasury-svc (`ValidateThresholds`): STATIC
values must be finite and zero or greater; a DYNAMIC tier needs a predicate
and cannot use the FMV basis. When both tiers are STATIC on the same basis,
breaching must be strictly below approaching on a MINIMUM monitor and strictly
above it on a MAXIMUM monitor; tiers on different bases are not compared. The
check interval and the alert group ID's shape are checked too. Unlike the
backend, which treats a missing value as 0, the CLI requires an explicit value
for every STATIC tier, including in `--input` bodies. Predicate syntax is
parsed by the backend.

`create` defaults to `alertEnabled: true` and `notifyOn: [APPROACHING,
BREACHING]`, matching the Treasury UI (the backend default for an empty
`notifyOn` is breaching-only). Override with `--alert-enabled=false` and
`--notify-on BREACHING`.

`update` sends only what you pass. Any flag for a tier replaces that whole
tier. A STATIC tier given by flags keeps the stored tier's basis unless
`--<tier>-basis` is given, so changing the value of a $50,000 FMV floor does
not turn it into a 50,000-unit floor. `--check-interval-minutes 0` goes back to
the default and `--alert-group ""` removes the monitor's group. The wallet and
currency of a monitor cannot be changed.

When an update changes a tier or the direction, the CLI first reads the stored
monitor (`GET`, also under `--dry-run`) and checks the resulting pair against
the stored direction and the stored other tier, as treasury-svc does.

Both commands accept `--input FILE` (or `-` for stdin) with a request body
instead of flags. The body may use every field treasury-svc accepts:
`direction`, `approaching`/`breaching` (with `mode`, `basis`, `value`, `rule`),
`fmvFiatId`, `checkIntervalMinutes`, and `alertGroupId`, plus the create-only
wallet and currency fields or the update-only partial fields. Tiers in
`--input` are sent as given (no basis is inherited). Input is decoded
strictly: unknown fields, such as server-populated `lastStatus` from
`monitors get`, are rejected.

## Re-evaluating monitors

treasury-svc evaluates monitors when balances change and on a schedule (each
monitor's check interval, 10 minutes by default), and has no dedicated
evaluate endpoint. The web
application's "Re-evaluate dynamic thresholds" button runs each dynamic
tier's template through `POST /analytics/queries/execute` and evaluates the
predicate in the browser only. Nothing is persisted.

`bitwave treasury monitors reevaluate` instead sends an empty update (`PUT`
with body `{}`) for each monitor. An empty partial update normally changes nothing on
the monitor (thresholds, basis, direction, FMV currency, interval, and group
stay as stored; see the FMV exception below), and treasury-svc evaluates a monitor right after every write,
so this refreshes and persists `lastStatus`/`lastBalance` and the rule
results. Consequences to be aware of:

- dynamic tiers execute their templates, which consumes query credits;
- a status change can fire or resolve alerts and send notifications;
- each call records a threshold-update event on the monitor;
- for a monitor with FMV thresholds, treasury-svc resolves its FMV currency on
  every write: a monitor with no stored FMV currency gets the organization's
  base currency pinned, and the write is refused with 400 when treasury-svc
  has no price service configured.

`--all` selects every monitor with a DYNAMIC tier; explicit IDs may name any
monitor. The CLI reads the monitors first (`GET`) to confirm the IDs and pick
the dynamic ones; `--dry-run` stops after those reads and sends no `PUT`.

## Alerts

```bash
bitwave treasury alerts list --status OPEN --tier BREACHING
bitwave treasury alerts ack ALERT_ID --yes
```

`--status` accepts `ACTIVE`, `ACKNOWLEDGED`, `RESOLVED`, or `OPEN` (active or
acknowledged). Filters are applied by treasury-svc. Acknowledging a resolved
alert returns HTTP 409.

## Alert channels

```bash
bitwave treasury channels get
bitwave treasury channels set --channel EMAIL \
  --target "ops@example.com,cfo@example.com" --dry-run
```

`set` upserts the named channel; other channels are unchanged. The stored
target is replaced by `--target`, so `--target` is required even when only
disabling a channel (`--enabled=false`). Channels:

- **EMAIL** (delivered): comma-separated recipients; an enabled EMAIL channel
  needs at least one valid address.
- **GROUP** (delivered): the organization's default alert group. The target is
  a group ID (at most 200 characters, no spaces or `/`); treasury-svc checks the
  group exists. Monitors without an alert group of their own route their
  alerts there: a bell notice, a task, and email to the group's members.
- **SLACK** and **WEBHOOK**: stored but not yet delivered.

`--input FILE` accepts a `{"channels":[...]}` body for several channels at
once.

`channels test` sends a real test notification (bell notice and email) to
`--group ID`, or to the default alert group when omitted, and reports what it
reached. The email also goes to the enabled EMAIL channel's recipients, as
alerts do. It requires `--yes` and supports `--dry-run`.

```bash
bitwave treasury channels set --channel GROUP --target GROUP_ID --yes
bitwave treasury channels test --yes
```

## Analytics templates

`templates list` returns templates tagged `treasury` by default, as the
Treasury UI's "Dynamic (query)" picker does. `--tag` (repeatable) and `--all`
change the filter. A template's `outputColumns` are the `$variables` a
predicate may reference, and its `parameters` are the `--<tier>-param` keys.

`templates execute` runs a template with `--param key=value` exactly as the
UI's re-evaluation does. It consumes query credits (HTTP 402 when the
organization's budget is exhausted), so it is treated as a write: it requires
`--yes` and supports `--dry-run`. A query above the service's large-query
threshold returns HTTP 409 with an estimate; re-run with
`--confirm-large-query`. A template always runs at its own cost tier (the
service ignores a requested cost tier for template runs, so the CLI has no
`--cost-tier` flag). Actions templates cannot run here: the service returns
HTTP 422, and the CLI explains that they run from inventory view reports.

## Not exposed

- analytics-query-svc `POST /templates` (create), `POST /queries/estimate`,
  `GET /queries/{id}`, and `GET /budget`: the Analytics pages use them, but
  Treasury does not.
- analytics-query-svc `/internal/budgets/*`: service-to-service only, not
  routed through the public gateway.
- treasury-svc `/health`.
