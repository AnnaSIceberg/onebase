package access

import (
	"slices"
	"strings"

	"github.com/ivantit66/onebase/internal/storage"
)

// ClientConditional reports whether this decision applies only at a client
// boundary and can be relaxed by the persisted row.
func (d FieldDecision) ClientConditional() bool {
	return d.clientMaskUnless != nil
}

// AllowsClientRow returns false if any classifier is missing, ambiguous or
// outside the values explicitly known to be public.
func (d FieldDecision) AllowsClientRow(row map[string]any) bool {
	if !d.ClientConditional() {
		return false
	}
	for field, allowed := range *d.clientMaskUnless {
		key, count := matchRowKeyStrict(row, field)
		if count != 1 || !allowedClientValue(allowed, row[key]) {
			return false
		}
	}
	return true
}

func allowedClientValue(allowed []string, value any) bool {
	return slices.ContainsFunc(allowed, func(s string) bool {
		return strings.EqualFold(s, strings.TrimSpace(toDisplayString(value)))
	})
}

// RestoreClientMaskClassifiers prevents a browser write from changing a
// classifier to unveil the genuine number on the next read.
func RestoreClientMaskClassifiers(decisions map[string]FieldDecision, stored, submitted map[string]any) {
	for _, d := range decisions {
		if !d.ClientConditional() || d.AllowsClientRow(stored) {
			continue
		}
		for field := range *d.clientMaskUnless {
			key, count := matchRowKeyStrict(stored, field)
			for candidate := range submitted {
				if !strings.EqualFold(candidate, field) {
					continue
				}
				if count == 1 {
					submitted[candidate] = stored[key]
				} else {
					delete(submitted, candidate)
				}
			}
		}
	}
}

// ClientHistoryDecisions preserves ordinary incoming call history when the
// record and its classifier changes establish that the number was public.
func ClientHistoryDecisions(decisions map[string]FieldDecision, stored map[string]any, entries []*storage.AuditEntry) map[string]FieldDecision {
	var result map[string]FieldDecision
	for field, d := range decisions {
		if !d.AllowsClientRow(stored) {
			continue
		}
		restricted := false
		for _, e := range entries {
			for classifier, allowed := range *d.clientMaskUnless {
				if strings.EqualFold(e.Field, classifier) &&
					(e.OldValue != nil && !allowedClientValue(allowed, e.OldValue) ||
						e.NewValue != nil && !allowedClientValue(allowed, e.NewValue)) {
					restricted = true
				}
			}
		}
		if !restricted {
			if result == nil {
				result = make(map[string]FieldDecision, len(decisions))
				for k, value := range decisions {
					result[k] = value
				}
			}
			delete(result, field)
		}
	}
	if result != nil {
		return result
	}
	return decisions
}
