# Notifications

liftoss can send **security alerts**, **milestones**, **releases**, a
**weekly or monthly digest** and a warning when a **collection keeps
failing** to a chat, a Matrix room, an inbox or your own service. Channels
belong to a workspace and are managed by its owners (**Notifications** in
the top bar, or `/api/v1/notification-channels`).

| Kind | Sends | Notes |
|---|---|---|
| `slack` | a message to an incoming webhook | the webhook URL is the secret |
| `discord` | a message to a channel webhook | same |
| `matrix` | a message to a room | homeserver URL, room ID (`!abc:example.org`, not an alias) and an access token; the account must be in the room |
| `email` | a plain-text email | needs `notifications.smtp` (see below) |
| `webhook` | the event as JSON | optional signing secret |

## Events

| Event | When |
|---|---|
| `security.alert` | a possible account takeover is detected: a new account can publish a package, a provenance regression, a re-pushed image tag (see [security advice](security-advice.md)). Announced once per finding, however long it stays open |
| `milestone.crossed` | installs or stars crossed a round number (1, 2 and 5 times each power of ten from 100). Only complete values count. When a project is first tracked, the thresholds it already passed are recorded silently: nothing is announced retroactively |
| `release.detected` | a release was published on a channel in the last 7 days and was not announced yet (up to 3 per collection). The releases a distribution already had when it was added are never announced |
| `listing.removed` | an entry that was listed in an MCP registry or directory is no longer found there (not found on two consecutive collections: one "not found" can be a mistake of the directory). Announced once per removal |
| `collection.failing` | a distribution has not been collected successfully for 3 days. Announced once per failure episode |
| `digest.weekly` | every Monday from 08:00 UTC: the last 7 days against the 7 before |
| `digest.monthly` | on the 1st from 08:00 UTC: the previous month against the one before |
| `collection.completed` | a distribution was collected (webhook only, see below) |
| `finding.opened` | a listing or security check opened a finding, or reopened one that was resolved (webhook only) |
| `finding.resolved` | an open finding is no longer produced by its check (webhook only) |

A digest lists, per project, the downloads of each channel that publishes
daily numbers with the change against the previous period, the releases of
the period and the open findings. It follows the project's data rules: a
comparison is only made when both periods are fully tracked, otherwise the
digest says how many days were tracked ("4 of 7 days tracked"), and a
channel without daily data shows a dash, never a zero. A worker that was
down on that morning still sends it within 48 hours, and each digest is
sent once per period however many workers run. It also gives the [adoption index](adoption.md) as of yesterday when a channel has enough history.

The announced events are listed in the project's activity
(`GET /api/v1/projects/{project}/activity`).

A channel receives the events it subscribed to, for the projects it
follows (every project unless some are picked). **Send a test** from the
page: the worker sends it and the outcome shows as the channel's last
status (`ok`, `HTTP 404`, `host not allowed`, `smtp: recipient rejected`…).

## Where liftoss may send

The operator decides, in `notifications.allowed_hosts` (default:
`hooks.slack.com`, `discord.com`, `discordapp.com`). A channel whose URL host
is not listed is refused when it is created, and the worker's outbound client
refuses it again when sending. URLs must be `https` on the default port, and
addresses that resolve to private ranges are refused at dial time, like for
every other outbound request. To send to your own receiver, add its host:

```yaml
notifications:
  allowed_hosts: ["hooks.slack.com", "hooks.example.org"]
```

## Email

Email goes through the SMTP server the operator configures; it is
unavailable until `notifications.smtp.host` is set:

```yaml
notifications:
  smtp:
    host: smtp.example.org
    port: 587
    username: liftoss
    password: ""        # prefer LIFTOSS_NOTIFICATIONS__SMTP__PASSWORD
    from: "liftoss@example.org"
    security: starttls  # starttls | tls | none (a local relay only)
```

The SMTP server is the one outbound connection that does not go through the
HTTP client: it is fixed by the operator, never chosen by a channel, which
only supplies a single, validated recipient address.

## Secrets

A channel's target (URL, Matrix token and room, email recipient, webhook signing secret) is encrypted at rest with
the same envelope encryption as stored credentials, decrypted only by the
worker right before sending, and never returned by the API, logged, written
to the audit log or put in an error. The channel list shows its host only (the recipient's domain for email).

## Webhook format

`POST` with `Content-Type: application/json` and `X-Liftoss-Event: <event>`:

```json
{
  "type": "milestone.crossed",
  "project": "Acme Widget",
  "project_slug": "widget",
  "project_id": "5f0b3c9e-…",
  "title": "Stars reached 1,000",
  "text": "Stars is at 1,043 (next milestone: 2,000).",
  "url": "https://liftoss.example.com/w/acme/projects/widget",
  "occurred_at": "2026-11-29T09:00:00Z",
  "data": { "metric": "stars", "threshold": 1000, "value": 1043 }
}
```

With a signing secret, `X-Liftoss-Signature: sha256=<hex>` is the
HMAC-SHA256 of the raw body: compute it and compare in constant time before
trusting a request.

Slack and Discord messages escape mentions: a package name can never ping a
channel.

Matrix messages carry a transaction ID derived from the event, so a
retried request is not posted twice.

## Not yet

Deliveries are best effort: a failed one is shown as the channel's last
status but not queued again, and a channel's projects can be changed through
the API but not yet from the page.

## Events for automation

`collection.completed`, `finding.opened` and `finding.resolved` are meant for
scripts and dashboards, not people: a first collection opens many findings and
every collection completes. Only a generic `webhook` channel can subscribe to
them; Slack, Discord, Matrix and email channels refuse them.

The body is the same JSON as every webhook event. `data` carries the details:

| Event | `data` |
|---|---|
| `collection.completed` | `registry`, `identifier`, `snapshots` (rows recorded) |
| `finding.opened`, `finding.resolved` | `finding_id`, `category` (`lint` or `security`), `rule`, `severity` |

A finding is announced when it changes state, once: a finding that stays open
is not announced again, and a dismissed finding that is seen again is not
reopened.
