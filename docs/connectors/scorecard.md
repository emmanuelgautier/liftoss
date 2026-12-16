# OpenSSF Scorecard

Package: `internal/connectors/scorecard`. Host: `api.scorecard.dev`. No
credential. Config: `collectors.scorecard.enabled` (default on).

Read after each GitHub collection; feeds the
[security advice](../security-advice.md).

## Endpoint

| Purpose | Endpoint | Docs |
|---|---|---|
| Latest Scorecard result of a repository | `GET https://api.scorecard.dev/projects/github.com/{owner}/{repo}` | [Scorecard API](https://api.scorecard.dev/) |

Scorecard scans about a million popular repositories every week. Any other
repository answers 404: liftoss shows "not in the Scorecard dataset" and
reports nothing, never a pass or a fail. Running
[ossf/scorecard-action](https://github.com/ossf/scorecard-action) in the
repository with `publish_results: true` adds it to the dataset.

A check score of -1 means "not applicable" and is ignored.

## Rate limiting

No documented limit. Client-side limit: 2 requests per second, burst 5.
One request per GitHub collection.
