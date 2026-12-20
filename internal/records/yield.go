package records

import "sort"

// YieldBucket is a summarized pass/fail count, either the overall total or one month.
type YieldBucket struct {
	Label  string // "Total" or "2026-07"
	Total  int
	Passed int
	Failed int
}

// FPYPct returns the first-pass yield percentage, or 0 if there are no records.
func (b YieldBucket) FPYPct() float64 {
	if b.Total == 0 {
		return 0
	}
	return float64(b.Passed) / float64(b.Total) * 100
}

// addYieldRecord tallies one record into a bucket's total/passed/failed counts.
func addYieldRecord(b *YieldBucket, anyFail bool) {
	b.Total++
	if anyFail {
		b.Failed++
	} else {
		b.Passed++
	}
}

// ComputeYieldBuckets aggregates records into an overall total bucket and, if
// grouped is true, one bucket per record_date month (ordered chronologically).
// A record counts as failed if any of its results failed (pass_fail = 0);
// otherwise it counts as passed, including records with no evaluated results yet.
func ComputeYieldBuckets(records []YieldRecord, grouped bool) (total YieldBucket, monthly []YieldBucket) {
	total.Label = "Total"
	monthBuckets := make(map[string]*YieldBucket)

	for _, rec := range records {
		addYieldRecord(&total, rec.AnyFail)

		if !grouped {
			continue
		}
		key := "Unknown"
		if rec.RecordDate != nil {
			key = rec.RecordDate.Format("2006-01")
		}
		mb, ok := monthBuckets[key]
		if !ok {
			mb = &YieldBucket{Label: key}
			monthBuckets[key] = mb
		}
		addYieldRecord(mb, rec.AnyFail)
	}

	if grouped {
		keys := make([]string, 0, len(monthBuckets))
		for key := range monthBuckets {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			monthly = append(monthly, *monthBuckets[key])
		}
	}
	return total, monthly
}
