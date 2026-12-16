// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// exportRow is one daily value of one distribution.
type exportRow struct {
	Day        string          `json:"day"`
	Metric     string          `json:"metric"`
	Registry   string          `json:"registry"`
	Identifier string          `json:"identifier"`
	Value      int64           `json:"value"`
	Quality    storage.Quality `json:"quality"`
}

// Export formats.
const (
	formatCSV  = "csv"
	formatJSON = "json"
)

var exportColumns = []string{"day", "metric", "registry", "identifier", "value", "quality"}

// exportMetrics are the metrics an export can carry, in output order.
var exportMetrics = []string{"downloads", "stars_delta", "active_installs", "views", "unique_visitors", "clones", "unique_cloners"}

// exportProject streams a project's daily values as CSV or JSON, one row
// per day, metric and distribution, with the data quality of each value.
// Days without data have no row: nothing is filled in. The query is one
// metric at a time, so memory stays bounded however long the range is.
func (s *Server) exportProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	format := q.Get("format")
	if format == "" {
		format = formatCSV
	}
	if format != formatCSV && format != formatJSON {
		writeError(w, r, s.log, badRequest("format must be csv or json"))
		return
	}
	metrics := exportMetrics
	if v := q["metric"]; len(v) > 0 {
		for _, m := range v {
			if !slices.Contains(exportMetrics, m) {
				writeError(w, r, s.log, badRequest("unknown metric "+m+": use "+strings.Join(exportMetrics, ", ")))
				return
			}
		}
		metrics = nil
		for _, m := range exportMetrics { // keep the documented order
			if slices.Contains(v, m) {
				metrics = append(metrics, m)
			}
		}
	}
	from, to, err := dateRange(r, 90)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}
	sc := principalFrom(r.Context()).Scope
	ds, err := s.Store.ListDistributions(r.Context(), sc, p.ID)
	if err != nil {
		writeError(w, r, s.log, err)
		return
	}

	name := p.Slug + "-" + from.Format(time.DateOnly) + "-" + to.Format(time.DateOnly)
	h := w.Header()
	h.Set("Content-Disposition", `attachment; filename="`+name+"."+format+`"`)
	h.Set("Cache-Control", "no-store")
	bw := bufio.NewWriter(w)
	var emit func(exportRow) error
	var finish func() error
	switch format {
	case formatCSV:
		h.Set("Content-Type", "text/csv; charset=utf-8")
		cw := csv.NewWriter(bw)
		_ = cw.Write(exportColumns)
		emit = func(r exportRow) error {
			return cw.Write([]string{r.Day, r.Metric, r.Registry, csvSafe(r.Identifier), strconv.FormatInt(r.Value, 10), string(r.Quality)})
		}
		finish = func() error { cw.Flush(); return cw.Error() }
	default:
		h.Set("Content-Type", "application/json")
		head, _ := json.Marshal(struct {
			Project string `json:"project"`
			From    string `json:"from"`
			To      string `json:"to"`
		}{p.Slug, from.Format(time.DateOnly), to.Format(time.DateOnly)})
		_, _ = bw.Write(head[:len(head)-1])
		_, _ = bw.WriteString(`,"rows":[`)
		first := true
		emit = func(r exportRow) error {
			if !first {
				_ = bw.WriteByte(',')
			}
			first = false
			return json.NewEncoder(trimNewline{bw}).Encode(r)
		}
		finish = func() error { _, err := bw.WriteString("]}\n"); return err }
	}

	// From here the status is committed: a failure can only cut the stream
	// short, which a client sees as a truncated (invalid) CSV or JSON.
	flusher, _ := w.(http.Flusher)
	for _, m := range metrics {
		series, err := s.Store.DailySeries(r.Context(), sc, p.ID, m, from, to)
		if err != nil {
			s.log.ErrorContext(r.Context(), "export failed", "error", err, "request_id", requestID(r.Context()))
			return
		}
		for _, d := range ds {
			if !d.Enabled {
				continue
			}
			for _, pt := range series[d.ID] {
				row := exportRow{Day: pt.Day.Format(time.DateOnly), Metric: m, Registry: d.Registry, Identifier: d.Identifier, Value: pt.Value, Quality: pt.Quality}
				if err := emit(row); err != nil {
					return
				}
			}
		}
		if err := bw.Flush(); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
	if err := finish(); err != nil {
		return
	}
	_ = bw.Flush()
}

// trimNewline drops the newline json.Encoder appends, so rows can be
// separated by commas.
type trimNewline struct{ w *bufio.Writer }

func (t trimNewline) Write(b []byte) (int, error) {
	n := len(b)
	if n > 0 && b[n-1] == '\n' {
		b = b[:n-1]
	}
	if _, err := t.w.Write(b); err != nil {
		return 0, err
	}
	return n, nil
}

// scopedName is a valid npm scoped package name: harmless in a spreadsheet
// although it starts with @.
var scopedName = regexp.MustCompile(`^@[a-z0-9~-][a-z0-9._~-]*/[a-z0-9~._-]+$`)

// csvSafe keeps a spreadsheet from running a cell as a formula: registry
// identifiers are untrusted text.
func csvSafe(s string) string {
	if s == "" || scopedName.MatchString(s) {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	}
	return s
}
