# Adoption index

Channels count different things: downloads (CI and bots included), image
pulls, installs. There is no honest weight between those units, so liftoss
does not add them into a score. The adoption index instead compares **each
channel with its own past**.

- **Per channel**: `100 × downloads of the last 30 days ÷ typical`, where
  *typical* is the median of the channel's rolling 30-day totals over the
  previous 12 months. 100 means "as usual"; 130 means 30% above its usual
  level.
- **Per project**: the channel indexes averaged with each channel's share of
  the recent downloads as weight. The weights come from the data and are shown
  next to each channel.

## What counts

- Only channels with a daily downloads series. Stars, dependents, Homebrew's
  rolling windows and Snap's installed base (a stock, not a flow) are not
  part of it.
- A channel needs 90 days of daily values before its last 30 days, and every
  one of the last 30 days. A missing day is never counted as zero: the
  channel is listed under "left out" with the reason.
- A channel whose usual level is zero has no ratio and is left out. When no
  included channel had a download in the last 30 days, the weights are
  undefined and there is no index.
- The index inherits the worst quality of its inputs: one `estimated` day
  makes it `estimated`.

## What it is not

It is not a measure of absolute adoption (the installs total on the overview
is that), and it is not comparable between projects. It answers "is adoption
growing or shrinking across everything we ship through?".

## Where to find it

- The project overview, "Adoption index" card.
- `GET /api/v1/projects/{project}/adoption` and the MCP tool `adoption_index`.
- A badge on the public server: `/badge/<workspace>/<project>/adoption.svg`
  ("adoption ↑ 28%", "steady" within 2% of usual) and `.json` for shields.io.
- A line in the weekly and monthly digests, computed as of yesterday.
