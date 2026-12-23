package records

import (
	"fmt"
	"net/url"
	"time"
)

// HistoryPoint is one timeline point (#478/#481): an edit day (At = local midnight) or a release
// (IsLock, At = the lock instant).
type HistoryPoint struct {
	At      time.Time
	IsLock  bool
	Query   string  // FormDefHistory query: at=<day>, or at=<lock instant>&since=<previous lock|"">
	Title   string  // tooltip, also the "Showing state after:" label
	PctLeft float64 // position along timeline bar (5–95%)
}

// BuildTimeline turns ListFormTimeline rows (oldest first) into timeline points (#481). Edit rows are
// bucketed per calendar day in loc, counting distinct steps; a day that has a release gets no edit dot
// (its edits show through the release's changed highlight). Revisions count back from currentRev: a
// point's revision is currentRev minus the releases after it, so releases older than form_events still
// count. Non-release events (unlocks) are skipped: audit log only (#487). Positions come from timelinePositions.
func BuildTimeline(rows []TimelineRow, loc *time.Location, currentRev int) []HistoryPoint {
	dayKey := func(t time.Time) string { return t.In(loc).Format("2006-01-02") }
	rev := currentRev // the revision in force at each point: start before every release, +1 per release
	lockDays := map[string]bool{}
	for _, row := range rows {
		if row.IsLock {
			lockDays[dayKey(row.At)] = true
			rev--
		}
	}
	var points []HistoryPoint
	prevLock := ""                         // the previous release's `at`, "" before the first
	curDay, steps := "", map[int]bool(nil) // rows arrive oldest first, so a day's edits are contiguous: its point is the last one
	for _, row := range rows {
		if row.EventType != "" && !row.IsLock {
			continue
		}
		if row.IsLock {
			rev++
			at := row.At.UTC().Format(time.RFC3339Nano)
			points = append(points, HistoryPoint{At: row.At, IsLock: true,
				Query: url.Values{"at": {at}, "since": {prevLock}}.Encode(),
				Title: fmt.Sprintf("Released Rev %d — %s — %s", rev, row.Username, row.At.In(loc).Format("2006-01-02 15:04"))})
			prevLock = at
			continue
		}
		key := dayKey(row.At)
		if lockDays[key] {
			continue
		}
		if key != curDay {
			l := row.At.In(loc)
			curDay, steps = key, map[int]bool{}
			points = append(points, HistoryPoint{At: time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc), Query: "at=" + key})
		}
		steps[row.FormRowID] = true
		plural, revLabel := "", "Draft"
		if len(steps) > 1 {
			plural = "s"
		}
		if rev > 0 {
			revLabel = fmt.Sprintf("Rev %d → draft of Rev %d", rev, rev+1)
		}
		points[len(points)-1].Title = fmt.Sprintf("%s — %d change%s — %s", key, len(steps), plural, revLabel)
	}
	times := make([]time.Time, len(points))
	for i, p := range points {
		times[i] = p.At
	}
	for i, pct := range timelinePositions(times, time.Now()) {
		points[i].PctLeft = pct
	}
	return points
}

// timelinePositions places the history dots (oldest first) along the timeline bar as percentages: the
// first at 5%, the Now dot (fixed at 95% in the template) after the last (#480). Each gap, including
// last→now, gets a fixed base share of the bar (so a burst of edits doesn't overlap) plus a share of the
// rest in proportion to its length capped at 20 days (so long quiet stretches don't swallow the bar).
// Too many gaps for the base share falls back to even spacing.
func timelinePositions(times []time.Time, now time.Time) []float64 {
	const barPct, basePct, maxGapDays = 90.0, 2.0, 20.0
	if len(times) == 0 {
		return nil
	}
	gap := func(a, b time.Time) float64 { return min(b.Sub(a).Hours()/24, maxGapDays) }
	cum := make([]float64, len(times))
	for i := 1; i < len(times); i++ {
		cum[i] = cum[i-1] + gap(times[i-1], times[i])
	}
	total := cum[len(times)-1] + gap(times[len(times)-1], now)
	base := min(basePct, barPct/float64(len(times))) // len(times) gaps, counting last→now
	scale := 0.0
	if total > 0 {
		scale = (barPct - base*float64(len(times))) / total
	}
	pcts := make([]float64, len(times))
	for i := range times {
		pcts[i] = 5 + base*float64(i) + scale*cum[i]
	}
	return pcts
}
