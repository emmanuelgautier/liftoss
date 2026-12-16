# Reach checklist

The **Reach** tab of a project is one ordered list of things to do to make
the project easier to find and adopt. It brings together what liftoss
already knows: listing problems on each registry, channels the project is
probably missing, and the fields only a registry's website can set.

The same list is available from the API
(`GET /api/v1/projects/{project}/reach`) and, read-only, from the
`reach_checklist` tool of liftoss's own MCP server (`/mcp`, or `liftoss mcp` over stdio).

## What is on the list

Each item says what to do, why it matters, how to do it, and where. Items
are grouped:

| Group | What it covers |
|---|---|
| Fix what registries show | descriptions, keywords, links, licenses, READMEs and icons ([listing consistency](listing-consistency.md)) |
| Be where users look | channels the project is not on yet, such as Homebrew or winget for a command-line program |
| Be found by agents and directories | MCP registry entries, tool descriptions, `AGENTS.md`, `llms.txt`, curated lists |
| Launch, docs and contribution | a README that sells the project in one screen, a launch post, a documentation site, a changelog, a contributing guide, good first issues |

An item is **automatic** when liftoss can check it: it resolves by itself the
next time the check passes. It is **by hand** when only you can do it, for
example a field on a registry's web page that no file or API sets.

## Project type and the suggestions that fit it

Some suggestions only make sense for some projects: release binaries for a
command-line program, tag hygiene for a container image, a documentation
site for a library. Without further information liftoss infers what the
project is from the channels it tracks, and says so in the page's note. To
state it yourself, add a `reach` section to `.liftoss.yaml`:

```yaml
version: 1
reach:
  types: [cli, library]            # library, cli, desktop-app, container, mcp-server, service
  skip: [catalog:launch-post]      # suggestions that never apply to this project
```

- **`types`** replaces the inferred types. When no type is known, only the
  general suggestions are shown.
- **`skip`** takes items off the list by key (see `key` in the API
  response). A skipped item is shown as not applicable with the note
  "skipped in .liftoss.yaml", and can only be brought back by editing the
  file. A skip never hides an item that is already done.

The suggestions that no registry can check, such as the launch post or the
awesome lists, come from a short curated catalog shipped with liftoss. You
tick them off yourself.

## Ticking items off

Maintainers and owners can act on an item:

- **Tick a by-hand item** with its checkbox once you did it, for example a
  field on a registry's web page. Untick it to reopen it.
- **Not applicable** takes an item off the list, with an optional note: a
  gap you chose not to fill, or a rule that does not suit the project.
  **Restore** brings it back. Dismissed items stay visible at the bottom and
  are not counted in "done of total".

Automatic items cannot be ticked: they are done when the check passes. A
listing finding dismissed here is dismissed in the Listings tab too, because
it is the same finding.

When liftoss can see the field itself, its check wins over a hand-made tick:
if you tick an item and the check still says it is not done, the item stays
open and your note is kept. A tick only counts where liftoss has no way to
look, such as a setting that exists on a registry's website only.

Changes are recorded in the workspace audit log. Viewers can read the list
but not change it.

## Impact and effort

Every item carries an **impact** (`high`, `medium`, `low`) and an **effort**
(`minutes`, `an hour`, `a day`). They are our judgement, written down in the
source and reviewed like any other change. They are not measurements, and
there is no score: the page shows how many items are done out of how many,
and nothing else.

Open items come first, most impactful and quickest first, then done items.
Findings resolved in the last 30 days are shown as done; older ones are
history and are left out.

## When little is known yet

A project with no tracked channel yet only gets the general suggestions
(the README, a launch post, awesome lists, a changelog, a contributing
guide, good first issues), and a note says that its type is unknown. Track a
distribution and wait for a collection, or declare the type in
`.liftoss.yaml` (see below), to get the rest. The list is built from what has
been collected, and a field liftoss has not seen is never reported as done.

## API

```sh
curl -H "Authorization: Bearer $LIFTOSS_API_KEY" \
  https://liftoss.example/api/v1/projects/widget/reach
```

```json
{
  "items": [
    {
      "key": "finding:github/topics-missing:none",
      "group": "listing",
      "title": "the repository has no topics",
      "why": "topics are how GitHub search and topic pages find the repository",
      "impact": "high",
      "effort": "minutes",
      "kind": "auto",
      "status": "todo",
      "source": "finding"
    }
  ],
  "done": 0, "open": 1, "dismissed": 0, "types": ["cli", "desktop-app"], "note": ""
}
```

`key` is stable: it identifies the same item from one request to the next.

Maintainers change an item with `PUT /api/v1/projects/{project}/reach/items`
(`{"key": "...", "status": "done" | "dismissed", "note": "..."}`) and reopen
it with `DELETE /api/v1/projects/{project}/reach/items?key=...`.
