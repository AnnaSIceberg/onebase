package compose

import (
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/report"
)

func compareReferenceRank(a, b report.ReferenceRank) int {
	if a.Text && b.Text {
		return strings.Compare(toStr(a.Value), toStr(b.Value))
	}
	return compareVals(a.Value, b.Value)
}

// SetReferenceRank keeps the exact reference rank and the minimum rank for a
// text group where several references can contribute to one caption.
func SetReferenceRank(ranks *report.ReferenceRanks, id uuid.UUID, label string, rank report.ReferenceRank) {
	if id != uuid.Nil {
		if ranks.ByID == nil {
			ranks.ByID = make(map[uuid.UUID]report.ReferenceRank)
		}
		ranks.ByID[id] = rank
	}
	if ranks.ByLabel == nil {
		ranks.ByLabel = make(map[string]report.ReferenceRank)
	}
	if prior, ok := ranks.ByLabel[label]; !ok || compareReferenceRank(rank, prior) < 0 {
		ranks.ByLabel[label] = rank
	}
}

func referenceRank(ranks *report.ReferenceRanks, id uuid.UUID, label any) (report.ReferenceRank, bool) {
	if ranks == nil {
		return report.ReferenceRank{}, false
	}
	if id != uuid.Nil {
		rank, ok := ranks.ByID[id]
		return rank, ok
	}
	rank, ok := ranks.ByLabel[toStr(label)]
	return rank, ok
}

func compareReferenceLabels(ranks *report.ReferenceRanks, a, b any) int {
	return compareReferenceGroups(ranks, uuid.Nil, uuid.Nil, a, b)
}

func compareReferenceGroups(ranks *report.ReferenceRanks, aID, bID uuid.UUID, a, b any) int {
	left, leftOK := referenceRank(ranks, aID, a)
	right, rightOK := referenceRank(ranks, bID, b)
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
		if spec.ReferenceOrder[strings.ToLower(field)] != nil {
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
			if ranks == nil {
				continue
			}
			left, right := buckets[i].label, buckets[j].label
			if len(fields) > 1 {
				left, right = buckets[i].values[field], buckets[j].values[field]
			}
			leftID := groupingOrderID(buckets[i].rows[0], spec, field)
			rightID := groupingOrderID(buckets[j].rows[0], spec, field)
			if c := compareReferenceGroups(ranks, leftID, rightID, left, right); c != 0 {
				return c < 0
			}
		}
		return false
	})
}

// The active level can split identical captions by native reference identity
// or by a separate projected UUID. Text-only levels keep their caption key.
func groupingOrderID(row Row, spec report.Composition, field string) uuid.UUID {
	switch key := rowGroupingKey(row, field, spec.GroupingKeys[field]).(type) {
	case referenceGroupID:
		return uuid.UUID(key)
	case projectedGroupKey:
		id, _ := uuid.Parse(toStr(key.value))
		return id
	default:
		return uuid.Nil
	}
}
