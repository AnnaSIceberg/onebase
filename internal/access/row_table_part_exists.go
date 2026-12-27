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

func tablePartRow(part *metadata.TablePart, register *metadata.Register) *metadata.Entity {
	if register != nil {
		return storage.RegisterPredicateEntity(register)
	}
	return &metadata.Entity{Fields: part.Fields}
}

type rowRegisterLookup interface {
	GetRegister(string) *metadata.Register
}

type tablePartOwnerReference struct {
	owner *metadata.Entity
	field metadata.Field
}

func tablePartPolicyTarget(p auth.RowPolicy, source *metadata.Entity, lookup EntityLookup) (*metadata.Entity, *metadata.TablePart, *metadata.Register, []tablePartOwnerReference, error) {
	if source == nil || p.TablePart == nil || p.TablePart.Where == nil || p.LinkedDocument != nil || p.LinkedCatalog != nil || p.LinkedInfoRegister != nil ||
		len(p.All) != 0 || len(p.Any) != 0 || p.Not != nil || p.Field != "" || p.Op != "" ||
		p.TextReference != "" || p.SameAs != "" || p.SoleRoleRead != nil || p.Value.User != "" || p.Value.UserAttr != "" ||
		p.Value.UserCard != nil || p.Value.LiteralSet || p.Value.Literal != nil || p.Value.List != nil {
		return nil, nil, nil, nil, fmt.Errorf("invalid table_part_exists policy")
	}
	if name := p.TablePart.RecorderRegister; name != "" {
		registry, ok := lookup.(rowRegisterLookup)
		if !ok || source.Kind != metadata.KindDocument || !source.Posting ||
			p.TablePart.Name != "" || p.TablePart.OwnerReference != "" || p.TablePart.OwnerValue != nil {
			return nil, nil, nil, nil, fmt.Errorf("table_part_exists recorder_register requires a posting document and a single register source")
		}
		register := registry.GetRegister(name)
		if register == nil {
			return nil, nil, nil, nil, fmt.Errorf("unknown accumulation register %q", name)
		}
		return source, nil, register, nil, nil
	}
	owner := source
	var path []tablePartOwnerReference
	if value := p.TablePart.OwnerValue; value != nil {
		if lookup == nil || p.TablePart.OwnerReference != "" {
			return nil, nil, nil, nil, fmt.Errorf("table_part_exists owner_value requires catalog metadata and its own selector")
		}
		owner = lookup.GetEntity(value.Catalog)
		if owner == nil || owner.Kind != metadata.KindCatalog {
			return nil, nil, nil, nil, fmt.Errorf("table_part_exists owner_value requires a catalog")
		}
	} else if p.TablePart.OwnerReference != "" {
		for _, name := range strings.Split(p.TablePart.OwnerReference, ".") {
			field, ok := referenceField(owner, strings.TrimSpace(name))
			if !ok || lookup == nil {
				return nil, nil, nil, nil, fmt.Errorf("table_part_exists owner_reference must follow typed references")
			}
			owner = lookup.GetEntity(field.RefEntity)
			if owner == nil || (owner.Kind != metadata.KindCatalog && owner.Kind != metadata.KindDocument) {
				return nil, nil, nil, nil, fmt.Errorf("table_part_exists owner_reference must point to a catalog or document")
			}
			path = append(path, tablePartOwnerReference{owner: owner, field: field})
		}
	}
	for i := range owner.TableParts {
		if strings.EqualFold(owner.TableParts[i].Name, p.TablePart.Name) {
			return owner, &owner.TableParts[i], nil, path, nil
		}
	}
	return nil, nil, nil, nil, fmt.Errorf("unknown row policy table part %q", p.TablePart.Name)
}

func compileTablePartExists(ctx context.Context, p auth.RowPolicy, source *metadata.Entity, user *auth.User, dc DecisionContext, op string, lint bool) (storage.Predicate, error) {
	deny := storage.Predicate{Deny: true}
	if op != "read" {
		return deny, fmt.Errorf("table_part_exists is supported for read policies")
	}
	owner, part, register, path, err := tablePartPolicyTarget(p, source, dc.Lookup)
	if err != nil {
		return deny, err
	}
	scope, err := compilePolicy(*p.TablePart.Where, user, tablePartRow(part, register), dc.Lookup,
		func(relation auth.RowPolicy, target *metadata.Entity) (storage.Predicate, error) {
			if relation.TablePart != nil && target.Kind == metadata.KindDocument && target != owner &&
				relation.TablePart.OwnerValue == nil && relation.TablePart.OwnerReference == "" {
				return compileTablePartExists(ctx, relation, target, user, dc, op, lint)
			}
			if op == "read" && relation.LinkedInfoRegister != nil && relation.LinkedInfoRegister.AccountPath != "" {
				return compileInfoRegisterLink(ctx, user, dc, op, lint, relation, target)
			}
			if target.Kind == metadata.KindDocument && relation.LinkedInfoRegister != nil &&
				relation.LinkedInfoRegister.AtField != "" {
				return compileInfoRegisterLink(ctx, user, dc, op, lint, relation, target)
			}
			return deny, fmt.Errorf("unsupported nested row relation in table_part_exists")
		})
	if err != nil {
		return deny, err
	}
	exists := &storage.TablePartExists{Owner: owner, Part: part, RecorderRegister: register, Scope: &scope}
	if value := p.TablePart.OwnerValue; value != nil {
		key, keyOK := concreteField(source, value.SourceField)
		lookupField, lookupOK := concreteField(owner, value.OwnerField)
		if !keyOK || key.RefEntity != "" || key.PII || key.ReportPII ||
			(key.Type != metadata.FieldTypeString && !metadata.IsEnum(key.Type)) ||
			!lookupOK || lookupField.Type != metadata.FieldTypeString || lookupField.RefEntity != "" || lookupField.PII || lookupField.ReportPII {
			return deny, fmt.Errorf("table_part_exists owner_value requires ordinary text keys")
		}
		exists.OwnerValueField = &lookupField
		if !lint {
			reader, ok := dc.TableParts.(interface {
				HasMatchingTablePartValue(context.Context, *storage.TablePartExists, string) (bool, error)
			})
			if !ok {
				return deny, fmt.Errorf("table_part_exists owner_value storage is unavailable")
			}
			exists.MatchOwnerValue = func(value string) (bool, error) {
				return reader.HasMatchingTablePartValue(ctx, exists, value)
			}
		}
		return storage.Predicate{Field: key.Name, TablePartExists: exists}, nil
	}
	if !lint {
		if dc.TableParts == nil {
			return deny, fmt.Errorf("table_part_exists storage is unavailable")
		}
		exists.Match = func(id uuid.UUID) (bool, error) {
			return dc.TableParts.HasMatchingTablePart(ctx, exists, id)
		}
	}
	policy := storage.Predicate{TablePartExists: exists}
	for i := len(path) - 1; i >= 0; i-- {
		step, inner := path[i], policy
		policy = storage.Predicate{Field: step.field.Name, RefEntity: step.owner, RefPredicate: &inner}
	}
	return policy, nil
}
