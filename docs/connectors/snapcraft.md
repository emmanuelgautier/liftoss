# Snapcraft

Package: `internal/connectors/snapcraft`. Hosts: `api.snapcraft.io`
(public), `dashboard.snapcraft.io` (publisher metrics).

## Endpoints

| Purpose | Endpoint | Docs |
|---|---|---|
| Channels, versions, release times, title, summary, license, publisher, snap ID | `GET https://api.snapcraft.io/v2/snaps/info/<name>?fields=title,summary,license,publisher,website,version,media,categories` with header `Snap-Device-Series: 16` (required) | [Snap Store API](https://api.snapcraft.io/docs/) |
| Publisher metrics: daily installed base by channel, country, version and operating system | `POST https://dashboard.snapcraft.io/dev/api/snaps/metrics` with one filter per metric: `{"filters":[{"snap_id","metric_name":"installed_base_by_channel","start","end"}, …]}` | [Dashboard API](https://dashboard.snapcraft.io/docs/api/snap.html#fetch-metrics-for-snaps) |

## Public data

- The latest version is the one on `latest/stable`; its release time is
  the earliest `released-at` across architectures.
- Every channel's version is kept in the listing (`channels`).
- The store listing's icon (`icon`), number of screenshots (`screenshots`)
  and categories (`categories`), from `media` and `categories`, for the
  [listing rules](../listing-consistency.md).
- Publisher username and validation status (`verified`, `starred`,
  `unproven`) feed the [security advice](../security-advice.md).

The store publishes **no public install counts**.

## Publisher metrics (owner only)

With a **Snapcraft login** credential attached to the Snapcraft
distribution of a **verified** project, the worker reads the last 30 days
of `installed_base_by_channel` on each collection and stores, per day, the
sum over channels (a device tracks one channel) as `active_installs`:
devices that had the snap installed that day.

- The same request also reads the installed base split by **country**,
  **version**, **operating system** and **channel** (`installed_base_by_country`,
  `installed_base_by_version`, `installed_base_by_operating_system`,
  `installed_base_by_channel`; all count devices). Each split is stored in
  `daily_breakdowns`, one row per key and day, and shown as **Installed base
  breakdown** on the project page and by
  `GET /api/v1/projects/{project}/breakdowns?dimension=country`. At most 30
  keys per split are kept; the smaller ones are summed day by day under
  `(other)`, so the parts still add up to the day's installed base. A split
  the store has no data for is left out.
- It is a level, not a count of new installs: the card shows the latest
  day, and it is not added to the cross-registry "installs" total.
- Days the store has no value for are left out, never stored as 0.
- It is owner-only, like GitHub traffic: never on `serve public`, badges
  or public JSON.

### Creating the credential

In the project's **Settings → Owner credentials**, pick the Snapcraft
distribution: the page shows the command for that snap, for example

```sh
snapcraft export-login --snaps widget --acls package_metrics --expires 2027-11-08 widget-metrics.login
```

Run it where you can sign in to the Snap Store (it asks for your Ubuntu
One login), load the file with **Choose file** (or paste its content),
then delete the file. `--snaps` and `--acls package_metrics` limit the
login to reading this snap's metrics: it cannot upload, release or change
anything. The expiry is stored with the credential.

The full output of `snapcraft export-login … -` (with its
"Exported login credentials:" header) is accepted too: liftoss keeps only
the credential. It checks the format when it is stored, encrypts it, and
only the worker decrypts it.

### How the request is authenticated

The exported login is base64 of
`{"t":"u1-macaroon","v":{"r":<root macaroon>,"d":<discharge macaroon>}}`.
Each request sends `Authorization: Macaroon root=<root>, discharge=<bound>`
where `<bound>` is the discharge bound to the root's signature, as
craft-store does. The Go implementation is tested against a vector
produced by pymacaroons (the library snapcraft uses) from made-up keys.

If the store answers 401/403 (login expired, or no `package_metrics` on
this snap), the public data is still collected and the card says so.
