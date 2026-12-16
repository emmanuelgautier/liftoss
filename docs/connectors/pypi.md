# PyPI

Package: `internal/connectors/pypi`. Hosts: `pypi.org`, `pypistats.org`. No
credential.

## Endpoints

| Purpose | Endpoint | Docs |
|---|---|---|
| Summary, keywords, classifiers, license, project URLs, README presence and content type, versions, upload times, roles | `GET https://pypi.org/pypi/{name}/json` | [JSON API](https://docs.pypi.org/api/json/) |
| Daily downloads | `GET https://pypistats.org/api/packages/{normalized-name}/overall?mirrors=false` | [pypistats API](https://pypistats.org/api/) |
| PEP 740 attestations of the 5 most recent versions (one file each, the wheel when there is one; 404 = none) | `GET https://pypi.org/integrity/{name}/{version}/{filename}/provenance` with `Accept: application/vnd.pypi.integrity.v1+json` | [Integrity API](https://docs.pypi.org/api/integrity/) |

`ownership.roles` lists the accounts that can publish. A project owned by
an organization lists no roles (the organization's members are not public);
liftoss then records no maintainers rather than an empty list, so the "new
maintainer" check stays silent.

Names are normalized per PEP 503 for pypistats (`My_Pkg` → `my-pkg`).

## Metrics

| Metric | Meaning | Daily value |
|---|---|---|
| `downloads` | downloads per day from PyPI's BigQuery dataset, as aggregated by pypistats.org | native |
| `versions` | releases on PyPI | none |

`collectors.pypistats.include_mirrors` switches between the
`without_mirrors` (default) and `with_mirrors` categories.

The most recent day pypistats returns may still be filling in, so it is
marked `partial` until the next collection overwrites it.

## History

pypistats.org only keeps about 180 days (the oldest day on 2026-11-07
was 2026-04-08), so that is all the backfill during collection covers. The
dashboard says "since <date>".

If pypistats has no data for a project yet (new package), the collection
notes it and stores no downloads, never zeros.

### Older history from BigQuery (optional)

PyPI's download logs are public in BigQuery
(`bigquery-public-data.pypi.file_downloads`), and pypistats.org is built from
them. `liftoss pypi-backfill` reads it for the days pypistats no longer has.
It is **off by default** and run by the operator, never by the worker:

1. In your own Google Cloud project, create a service account with the role
   `roles/bigquery.jobUser` and nothing else, and download its JSON key.
2. Configure it (the key is only read by this command):

   ```yaml
   collectors:
     pypi_bigquery:
       enabled: true
       project_id: my-gcp-project            # the project that is billed
       credentials_file: /run/secrets/bigquery-jobuser.json
       max_bytes_billed: 10737418240          # hard cap per query: 10 GiB
   ```

3. See what a range would cost, then run it:

   ```sh
   liftoss pypi-backfill --workspace acme --project widget --from 2024-01-01
   liftoss pypi-backfill --workspace acme --project widget --from 2024-01-01 --run
   ```

   Without `--run` it only performs a dry run (free): the bytes the query
   would process and an approximate price (`price_per_tib_usd`, which you
   should check against your own BigQuery pricing). With `--run` the query is
   sent with `maximumBytesBilled`, so BigQuery refuses it rather than bill
   more than the cap.

What it stores:

- only days **before** the first day pypistats provided, and never a day that
  already has a value;
- quality `estimated`: the count is the dataset's downloads without the
  known mirror clients (`bandersnatch`, `z3c.pypimirror`, `Artifactory`,
  `devpi`), which is close to, but not guaranteed to match, pypistats.org's
  figure; the dashboard shows the days as estimated;
- an entry in the audit log (`backfill.pypi_bigquery`).

The command talks to `bigquery.googleapis.com` and `oauth2.googleapis.com`
through its own client: the worker's allowlist does not learn these hosts.
The package name is sent as a query parameter (PEP 503 normalized), never
inside the SQL.

## Rate limiting

pypistats asks clients to be gentle (its data changes once a day):
client-side limit 1 request every 2 seconds. PyPI: 5 requests per second.
The JSON API sends `ETag`.
