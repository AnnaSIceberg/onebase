package access

import (
	"context"
	"fmt"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

// TablePartReadFilter applies the current actor's ordinary access to each
// referenced record. The enclosing entity must also pass its policy.
func TablePartReadFilter(ctx context.Context, user *auth.User, part metadata.TablePart, dc DecisionContext) (*storage.Predicate, error) {
	if part.ReadRowsByReference == "" || user == nil || user.IsAdmin {
		return nil, nil
	}
	field, ok := part.RowReadReference()
	if !ok || dc.Lookup == nil {
		return nil, fmt.Errorf("invalid table part read scope on %q", part.Name)
	}
	target := dc.Lookup.GetEntity(field.RefEntity)
	if target == nil || (target.Kind != metadata.KindCatalog && target.Kind != metadata.KindDocument) {
		return nil, fmt.Errorf("table part read scope %q needs a catalog or document reference", part.Name)
	}
	dec, err := DecideWithContext(ctx, user, string(target.Kind), target.Name, "read", target, dc)
	if err != nil {
		return nil, err
	}
	if !dec.Allowed {
		return &storage.Predicate{Deny: true}, nil
	}
	scope := dec.Predicate
	if dec.Unrestricted {
		if target.Kind == metadata.KindCatalog && part.RowReferenceTarget == "" {
			return nil, nil
		}
		scope = &storage.Predicate{Field: "id", Op: "not_empty"}
	}
	return &storage.Predicate{Field: field.Name, RefEntity: target, RefPredicate: scope, TextReference: part.RowReferenceTarget != ""}, nil
}
