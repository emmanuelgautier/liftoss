// SPDX-License-Identifier: AGPL-3.0-only

package insights

import (
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/lint"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// Reach item statuses, kinds and sources.
const (
	ReachTodo      = "todo"
	ReachDone      = "done"
	ReachDismissed = "dismissed"

	ReachAuto   = "auto"   // resolves by itself when the underlying check passes
	ReachManual = "manual" // ticked by a maintainer

	SourceFinding  = "finding"
	SourceCoverage = "coverage"
	SourceKit      = "kit"
	SourceCatalog  = "catalog"
)

// resolvedWindow is how long a resolved finding stays on the list as done.
const resolvedWindow = 30 * 24 * time.Hour

// ReachItem is one thing to do to make the project easier to find and adopt.
// Impact and Effort are editorial labels, not measurements.
type ReachItem struct {
	Key      string `json:"key"`
	Group    string `json:"group"`
	Title    string `json:"title"`
	Why      string `json:"why,omitempty"`
	How      string `json:"how,omitempty"`
	Link     string `json:"link,omitempty"`
	Impact   string `json:"impact"`
	Effort   string `json:"effort"`
	Kind     string `json:"kind"`
	Status   string `json:"status"`
	Source   string `json:"source"`
	Registry string `json:"registry,omitempty"`
	Note     string `json:"note,omitempty"`
}

// Reach is a project's checklist. The counts are real counts of Items: there
// is no score.
type Reach struct {
	Items     []ReachItem `json:"items"`
	Done      int         `json:"done"`
	Open      int         `json:"open"`
	Dismissed int         `json:"dismissed"`
	Types     []string    `json:"types"`
	Note      string      `json:"note"`
}

// ReachInput is everything BuildReach reads. It performs no I/O.
type ReachInput struct {
	Findings      []storage.Finding
	Distributions []storage.Distribution
	Coverage      Coverage
	Checklist     []lint.ChecklistItem
	// State is what maintainers decided by hand. It applies to coverage and
	// kit items; findings keep their own status.
	State []storage.ReachState
	// Types are the project types declared in .liftoss.yaml; without them the
	// types are inferred from Coverage.Kinds.
	Types []string
	// Skip lists item keys that .liftoss.yaml declares never applicable.
	Skip []string
	Now  time.Time
}

// SkippedNote is the note of an item the manifest skips.
const SkippedNote = "skipped in .liftoss.yaml"

// SkippedInManifest reports whether the item is dismissed by .liftoss.yaml,
// which is the only place to undo it.
func (i ReachItem) SkippedInManifest() bool {
	return i.Status == ReachDismissed && i.Note == SkippedNote
}

// BuildReach merges findings, distribution gaps and the listing kit into
// one ranked checklist.
func BuildReach(in ReachInput) Reach {
	state := map[string]storage.ReachState{}
	for _, st := range in.State {
		state[st.ItemKey] = st
	}
	registryOf := map[uuid.UUID]string{}
	for _, d := range in.Distributions {
		registryOf[d.ID] = d.Registry
	}
	items := []ReachItem{}

	for _, f := range in.Findings {
		status, ok := findingStatus(f, in.Now)
		if !ok {
			continue
		}
		registry := ""
		if f.DistributionID != nil {
			registry = registryOf[*f.DistributionID]
		}
		group, impact, effort := ruleImpact(f.Rule)
		items = append(items, ReachItem{
			Key: FindingKey(f), Group: group, Title: f.Title, Why: ruleWhy(f.Rule), How: findingFix(f),
			Impact: impact, Effort: effort, Kind: ReachAuto, Status: status, Source: SourceFinding, Registry: registry,
		})
	}

	for _, g := range in.Coverage.Gaps {
		impact := ImpactLow
		if g.Priority == PriorityRecommended {
			impact = ImpactMedium
		}
		it := ReachItem{
			Key: "coverage:" + g.Registry, Group: GroupDistribution, Title: "Publish on " + g.Registry, Why: g.Reason,
			Impact: impact, Effort: EffortHour, Kind: ReachAuto, Status: ReachTodo, Source: SourceCoverage, Registry: g.Registry,
		}
		// The gap closes by itself once the channel is tracked, so it cannot be
		// ticked by hand: only declared not applicable.
		if st, ok := state[it.Key]; ok && st.Status == ReachDismissed {
			it.Status, it.Note = ReachDismissed, st.Note
		}
		items = append(items, it)
	}

	for _, c := range in.Checklist {
		it := ReachItem{
			Key: "kit:" + c.Registry + ":" + c.Field, Group: GroupListing, Title: c.Label,
			Why: "set by hand on the " + c.Registry + " page: no file or API can change it",
			How: "open the page and set it", Link: c.SettingsURL,
			Impact: ImpactLow, Effort: EffortMinutes, Kind: ReachManual, Status: ReachTodo, Source: SourceKit, Registry: c.Registry,
		}
		// "unknown" is a todo: liftoss cannot see the field, so it is never "done".
		// When liftoss can see the field, its check is authoritative; a hand-made
		// decision only counts where the check has nothing to say.
		if c.Status != lint.StatusUnknown {
			it.Kind = ReachAuto // liftoss can see the field: its check decides, not a tick
		}
		st, decided := state[it.Key]
		switch {
		case c.Status == lint.StatusDone:
			it.Status = ReachDone
		case decided && st.Status == ReachDismissed:
			it.Status, it.Note = ReachDismissed, st.Note
		case decided && st.Status == ReachDone && c.Status == lint.StatusUnknown:
			it.Status, it.Note = ReachDone, st.Note
		case decided:
			it.Note = st.Note // the check says it is still to do: the note stays
		}
		items = append(items, it)
	}

	types := catalogTypes(in.Types, in.Coverage.Kinds)
	for _, e := range reachCatalog {
		if !e.applies(types) {
			continue
		}
		it := ReachItem{
			Key: "catalog:" + e.ID, Group: e.Group, Title: e.Title, Why: e.Why, How: e.How, Link: e.Link,
			Impact: e.Impact, Effort: e.Effort, Kind: ReachManual, Status: ReachTodo, Source: SourceCatalog,
		}
		if st, ok := state[it.Key]; ok {
			it.Status, it.Note = st.Status, st.Note
		}
		items = append(items, it)
	}

	// A skip in the manifest takes an open item off the list. An item that is
	// already done stays done: a check that passes is never hidden.
	skip := map[string]bool{}
	for _, k := range in.Skip {
		skip[k] = true
	}
	for i := range items {
		if skip[items[i].Key] && items[i].Status == ReachTodo {
			items[i].Status, items[i].Note = ReachDismissed, SkippedNote
		}
	}

	declared := in.Types
	// What is shown is what the catalog was filtered with, so the user can
	// copy it into reach.types.
	shown := append([]string{}, types...)
	sortReach(items)
	r := Reach{Items: items, Types: shown}
	for _, it := range items {
		switch it.Status {
		case ReachDone:
			r.Done++
		case ReachDismissed:
			r.Dismissed++
		default:
			r.Open++
		}
	}
	var notes []string
	switch {
	case len(items) == 0:
		notes = append(notes, "nothing to suggest yet: track a distribution and wait for a collection to get suggestions")
	case r.Open == 0:
		notes = append(notes, "everything on this list is done or dismissed")
	}
	if len(declared) == 0 && len(items) > 0 {
		if len(shown) > 0 {
			notes = append(notes, "the project type is inferred from the channels tracked; declare it in .liftoss.yaml (reach.types) to correct it")
		} else {
			notes = append(notes, "the project type is unknown, so only the general suggestions are shown; declare it in .liftoss.yaml (reach.types)")
		}
	}
	r.Note = strings.Join(notes, "; ")
	return r
}

// FindingKey is the stable key of the item a finding produces.
func FindingKey(f storage.Finding) string {
	dist := "none"
	if f.DistributionID != nil {
		dist = f.DistributionID.String()
	}
	return "finding:" + f.Rule + ":" + dist
}

// findingStatus maps a finding to a checklist status. A finding resolved
// long ago is history, not an achievement, and is left out.
func findingStatus(f storage.Finding, now time.Time) (string, bool) {
	switch f.Status {
	case "open":
		return ReachTodo, true
	case "dismissed":
		return ReachDismissed, true
	case "resolved":
		if f.ResolvedAt != nil && now.Sub(*f.ResolvedAt) <= resolvedWindow {
			return ReachDone, true
		}
	}
	return "", false
}

// findingFix reads the suggested fix a lint finding carries in its detail.
func findingFix(f storage.Finding) string {
	var d struct {
		Fix string `json:"fix"`
	}
	if json.Unmarshal(f.Detail, &d) != nil {
		return ""
	}
	return d.Fix
}

var (
	statusRank = map[string]int{ReachTodo: 0, ReachDone: 1, ReachDismissed: 2}
	impactRank = map[string]int{ImpactHigh: 0, ImpactMedium: 1, ImpactLow: 2}
	effortRank = map[string]int{EffortMinutes: 0, EffortHour: 1, EffortDay: 2}
)

// sortReach orders open items first, then done, then dismissed; within a
// status by impact, then effort, then key, so the order is deterministic.
func sortReach(items []ReachItem) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if statusRank[a.Status] != statusRank[b.Status] {
			return statusRank[a.Status] < statusRank[b.Status]
		}
		if impactRank[a.Impact] != impactRank[b.Impact] {
			return impactRank[a.Impact] < impactRank[b.Impact]
		}
		if effortRank[a.Effort] != effortRank[b.Effort] {
			return effortRank[a.Effort] < effortRank[b.Effort]
		}
		return a.Key < b.Key
	})
}
