package access

import (
	"context"
	"fmt"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

// TablePartReadFilter applies the current actor's ordinary access to each
// referenced catalog record. The enclosing catalog must also pass its policy.
func TablePartReadFilter(ctx context.Context, user *auth.User, part metadata.TablePart, dc DecisionContext) (*storage.Predicate, error) {
	if !part.HasRowReadScope() || user == nil || user.IsAdmin {
		return nil, nil
	}
	if dc.Lookup == nil {
		return nil, fmt.Errorf("invalid table part read scope on %q", part.Name)
	}
	specs := part.ReadRowsByReferences
	if len(specs) == 0 {
		specs = []metadata.TablePartReferenceScope{{Field: part.ReadRowsByReference}}
	}
	var filters []storage.Predicate
	for _, spec := range specs {
		filter, err := tablePartReferenceFilter(ctx, user, part, spec, dc)
		if err != nil {
			return nil, err
		}
		if filter != nil {
			filters = append(filters, *filter)
		}
	}
	switch len(filters) {
	case 0:
		return nil, nil
	case 1:
		return &filters[0], nil
	default:
		return &storage.Predicate{All: filters}, nil
	}
}

func tablePartReferenceFilter(ctx context.Context, user *auth.User, part metadata.TablePart, spec metadata.TablePartReferenceScope, dc DecisionContext) (*storage.Predicate, error) {
	field, ok := part.RowReadColumn(spec.Field)
	if !ok {
		return nil, fmt.Errorf("invalid table part read scope on %q", part.Name)
	}
	target := dc.Lookup.GetEntity(field.RefEntity)
	if target == nil || target.Kind != metadata.KindCatalog {
		return nil, fmt.Errorf("table part read scope %q needs a catalog reference", part.Name)
	}
	dec, err := DecideWithContext(ctx, user, "catalog", target.Name, "read", target, dc)
	if err != nil {
		return nil, err
	}
	if dec.Allowed && dec.Unrestricted {
		return nil, nil
	}
	filter := storage.Predicate{Deny: true}
	if dec.Allowed {
		filter = storage.Predicate{Field: field.Name, RefEntity: target, RefPredicate: dec.Predicate}
	}
	if spec.AllowEmpty {
		filter = storage.Predicate{Any: []storage.Predicate{{Field: field.Name, Op: "empty"}, filter}}
	}
	return &filter, nil
}
