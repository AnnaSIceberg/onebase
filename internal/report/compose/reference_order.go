package compose

import (
	"sort"
	"strings"

	"github.com/ivantit66/onebase/internal/report"
)

func compareReferenceRank(a, b report.ReferenceRank) int {
	if a.Text && b.Text {
		return strings.Compare(toStr(a.Value), toStr(b.Value))
	}
	return compareVals(a.Value, b.Value)
}

// SetReferenceRank uses the lowest order if two records share a visible label.
// This preserves the report's existing grouping identity.
func SetReferenceRank(ranks map[string]report.ReferenceRank, label string, rank report.ReferenceRank) {
	if prior, ok := ranks[label]; !ok || compareReferenceRank(rank, prior) < 0 {
		ranks[label] = rank
	}
}

func compareReferenceLabels(ranks map[string]report.ReferenceRank, a, b any) int {
	left, leftOK := ranks[toStr(a)]
	right, rightOK := ranks[toStr(b)]
	switch {
	case leftOK && rightOK:
		if order := compareReferenceRank(left, right); order != 0 {
			return order
		}
	case leftOK:
		return -1
	case rightOK:
		return 1
	}
	return compareVals(a, b)
}

func hasReferenceOrder(spec report.Composition, fields []string) bool {
	for _, field := range fields {
		if len(spec.ReferenceOrder[strings.ToLower(field)]) != 0 {
			return true
		}
	}
	return false
}

func sortReferenceBuckets(buckets []reportGroupBucket, spec report.Composition, fields []string) {
	if len(buckets) < 2 || !hasReferenceOrder(spec, fields) {
		return
	}
	sort.SliceStable(buckets, func(i, j int) bool {
		for _, field := range fields {
			ranks := spec.ReferenceOrder[strings.ToLower(field)]
			if len(ranks) == 0 {
				continue
			}
			left, right := buckets[i].label, buckets[j].label
			if len(fields) > 1 {
				left, right = buckets[i].values[field], buckets[j].values[field]
			}
			if c := compareReferenceLabels(ranks, left, right); c != 0 {
				return c < 0
			}
		}
		return false
	})
}
