package access

import (
	"strings"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
)

// ResultDisplayPlan applies only to a built-in renderer's dedicated batch query.
// The standard plan still rejects unsafe predicates, expressions and ambiguity.
// Require a document key and explicit display aliases. An explicit disclosure applies only to the full named batch.
func ResultDisplayPlan(u *auth.User, res query.Result, lookup func(string, string) *metadata.Entity, fields, disclose []string) QueryMaskPlan {
	plan := ReportOutputQueryMaskPlan(u, res, lookup)
	if plan.Denied != "" || plan.Empty() || u == nil || !res.Projection.Simple || len(res.Sources) == 0 || len(fields) == 0 {
		return plan
	}
	// Reference presentations introduce implicit catalog reads. Do not
	// accept explicit joins, hidden labels or projections across documents.
	var src query.SourceOccurrence
	for _, occ := range res.SourceOccurrences {
		if occ.ImplicitReference {
			if occ.Kind != "catalog" || !u.Has(occ.Kind, occ.Name, "read") {
				return plan
			}
			meta := lookup(occ.Kind, occ.Name)
			if meta == nil || ReportOutputLabelProtected(meta) {
				return plan
			}
			for name := range ReportOutputFieldDecisions(u, occ.Kind, occ.Name, meta) {
				if strings.EqualFold(name, "Наименование") {
					return plan
				}
			}
			continue
		}
		if src.Kind != "" || occ.Virtual {
			return plan
		}
		src = occ
	}
	if src.Kind != "document" || src.TablePart != "" || !u.Has(src.Kind, src.Name, "read") {
		return plan
	}
	keyed := false
	for _, c := range res.Projection.Columns {
		if c.Star || len(c.Path) != 2 || !strings.EqualFold(c.Path[0], src.Qualifier) || len(c.Fields) == 0 || len(c.Fields) > 2 || (len(c.Fields) == 2 && !strings.EqualFold(c.Fields[1], "Наименование")) || !strings.EqualFold(c.Fields[0], c.Path[1]) {
			return plan
		}
		name := c.Path[1]
		if strings.EqualFold(name, "Ссылка") && strings.EqualFold(c.Alias, "КлючСтроки") {
			keyed = true
			continue
		}
		if !strings.EqualFold(c.Alias, "Печать"+name) {
			return plan
		}
		found := false
		for _, f := range fields {
			if strings.EqualFold(f, src.Kind+"."+src.Name+"."+name) {
				found = true
				break
			}
		}
		if !found {
			return plan
		}
	}
	if !keyed {
		return plan
	}
	regular := QueryMaskPlanFor(u, res, lookup)
	if regular.Denied != "" || len(disclose) == 0 || len(res.Projection.Columns) != len(fields)+1 {
		return regular
	}
	// Require an exact, ordered projection including every configured field.
	// Output names, unlike logical names, are normalized by the compiler.
	for i, c := range res.Projection.Columns {
		if i == 0 {
			if !strings.EqualFold(c.Path[1], "Ссылка") {
				return regular
			}
			continue
		}
		if !strings.EqualFold(fields[i-1], src.Kind+"."+src.Name+"."+c.Path[1]) {
			return regular
		}
	}
	for i, field := range fields {
		for _, allowed := range disclose {
			if strings.EqualFold(allowed, field) {
				delete(regular.byColumn, res.Projection.Columns[i+1].Output)
			}
		}
	}
	return regular
}
