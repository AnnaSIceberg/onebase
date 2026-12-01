package access

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

type tablePartResolver interface {
	HasMatchingTablePart(context.Context, *storage.TablePartExists, uuid.UUID) (bool, error)
}

func tablePartRow(part *metadata.TablePart) *metadata.Entity {
	return &metadata.Entity{Fields: part.Fields}
}

func tablePartPolicyTarget(p auth.RowPolicy, source *metadata.Entity, lookup EntityLookup) (*metadata.Entity, *metadata.TablePart, metadata.Field, error) {
	if source == nil || p.TablePart == nil || p.TablePart.Where == nil || p.LinkedDocument != nil || p.LinkedInfoRegister != nil || p.SameReference != "" ||
		len(p.All) != 0 || len(p.Any) != 0 || p.Not != nil || p.Field != "" || p.Op != "" ||
		p.TextReference != "" || p.SameAs != "" || p.SoleRoleRead != nil || p.Value.User != "" || p.Value.UserAttr != "" ||
		p.Value.UserCard != nil || p.Value.LiteralSet || p.Value.Literal != nil || p.Value.List != nil {
		return nil, nil, metadata.Field{}, fmt.Errorf("invalid table_part_exists policy")
	}
	owner := source
	var ref metadata.Field
	if p.TablePart.OwnerReference != "" {
		field, ok := referenceField(source, strings.TrimSpace(p.TablePart.OwnerReference))
		if !ok || lookup == nil {
			return nil, nil, ref, fmt.Errorf("table_part_exists owner_reference must be a typed reference")
		}
		owner = lookup.GetEntity(field.RefEntity)
		if owner == nil || (owner.Kind != metadata.KindCatalog && owner.Kind != metadata.KindDocument) {
			return nil, nil, ref, fmt.Errorf("table_part_exists owner_reference must point to a catalog or document")
		}
		ref = field
	}
	for i := range owner.TableParts {
		if strings.EqualFold(owner.TableParts[i].Name, p.TablePart.Name) {
			return owner, &owner.TableParts[i], ref, nil
		}
	}
	return nil, nil, ref, fmt.Errorf("unknown row policy table part %q", p.TablePart.Name)
}

func compileTablePartExists(ctx context.Context, p auth.RowPolicy, source *metadata.Entity, user *auth.User, dc DecisionContext, op string, lint bool) (storage.Predicate, error) {
	deny := storage.Predicate{Deny: true}
	if op != "read" {
		return deny, fmt.Errorf("table_part_exists is supported for read policies")
	}
	owner, part, ref, err := tablePartPolicyTarget(p, source, dc.Lookup)
	if err != nil {
		return deny, err
	}
	scope, err := compilePolicy(*p.TablePart.Where, user, tablePartRow(part), dc.Lookup,
		func(auth.RowPolicy, *metadata.Entity) (storage.Predicate, error) {
			return deny, fmt.Errorf("nested row relation in table_part_exists is unsupported")
		})
	if err != nil {
		return deny, err
	}
	exists := &storage.TablePartExists{Owner: owner, Part: part, Scope: &scope}
	if !lint {
		if dc.TableParts == nil {
			return deny, fmt.Errorf("table_part_exists storage is unavailable")
		}
		exists.Match = func(id uuid.UUID) (bool, error) {
			return dc.TableParts.HasMatchingTablePart(ctx, exists, id)
		}
	}
	policy := storage.Predicate{TablePartExists: exists}
	if ref.RefEntity != "" {
		return storage.Predicate{Field: ref.Name, RefEntity: owner, RefPredicate: &policy}, nil
	}
	return policy, nil
}
