# Exporting your data

The registries throw their history away; liftoss keeps it, and lets you take it
with you. Every project's daily values can be downloaded as CSV or JSON, from
the chart on the project's page (**CSV** / **JSON** buttons, for the range
shown) or from the API:

```sh
curl -H "Authorization: Bearer $LIFTOSS_KEY" \
  "https://liftoss.example.org/api/v1/projects/widget/export?from=2026-01-01&to=2026-03-31" \
  -o widget.csv

curl -H "Authorization: Bearer $LIFTOSS_KEY" \
  "https://liftoss.example.org/api/v1/projects/widget/export?format=json&metric=downloads"
```

| Parameter | Meaning |
|---|---|
| `format` | `csv` (default) or `json` |
| `metric` | `downloads`, `stars_delta`, `active_installs`, `views`, `unique_visitors`, `clones`, `unique_cloners`; repeat it for several. Without it, every metric |
| `from`, `to` | `YYYY-MM-DD`; `to` defaults to yesterday and `from` to 90 days before `to`. At most 3 years |

One row per day, metric and distribution:

```csv
day,metric,registry,identifier,value,quality
2026-01-10,downloads,npm,@acme/widget,120,complete
2026-01-12,downloads,npm,@acme/widget,80,partial
```

- `quality` is `complete`, `partial`, `estimated` or `unavailable`: the same
  labels as the dashboard. Filter on it before you add numbers up.
- A day with no data has **no row**; liftoss never writes a zero it did not
  observe.
- Views, clones and their unique counts exist only when a GitHub token with
  traffic access is stored for the project's workspace.
- Registry identifiers are untrusted text. In CSV, one that a spreadsheet could
  run as a formula (starting with `=`, `+`, `-` or `@`, except an npm scoped
  name like `@acme/widget`) is prefixed with an apostrophe. JSON is exact.

The response is streamed, one metric at a time. A connection that drops
mid-way leaves a truncated file: check that a JSON export parses.
