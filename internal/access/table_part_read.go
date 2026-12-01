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
	if part.ReadRowsByReference == "" || user == nil || user.IsAdmin {
		return nil, nil
	}
	field, ok := part.RowReadReference()
	if !ok || dc.Lookup == nil {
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
	if !dec.Allowed {
		return &storage.Predicate{Deny: true}, nil
	}
	if dec.Unrestricted {
		return nil, nil
	}
	return &storage.Predicate{Field: field.Name, RefEntity: target, RefPredicate: dec.Predicate}, nil
}
