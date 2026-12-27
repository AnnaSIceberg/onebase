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

type linkedInfoRegisterResolver interface {
	HasLinkedInfoRegister(context.Context, *storage.LinkedInfoRegister, uuid.UUID) (bool, error)
}

type optionalInfoRegisterResolver interface {
	LinkedInfoRegisterMatchIfPresent(context.Context, *storage.LinkedInfoRegister, uuid.UUID) (*bool, error)
}

type datedInfoRegisterResolver interface {
	LinkedInfoRegisterMatchAt(context.Context, *storage.LinkedInfoRegister, uuid.UUID, any) (*bool, error)
}

type linkedInfoRegisterLookup interface {
	GetInfoRegister(string) *metadata.InfoRegister
}

type linkedInfoRegisterScopeKey struct{}

func compileInfoRegisterLink(ctx context.Context, user *auth.User, dc DecisionContext, op string, lint bool, p auth.RowPolicy, source *metadata.Entity) (storage.Predicate, error) {
	deny := storage.Predicate{Deny: true}
	lookup, ok := dc.Lookup.(linkedInfoRegisterLookup)
	keyName := strings.TrimSpace(p.Field)
	src := p.LinkedInfoRegister
	atFieldName := strings.TrimSpace(src.AtField)
	useRowID := source != nil && (source.Kind == metadata.KindCatalog || source.Kind == metadata.KindDocument) &&
		strings.EqualFold(keyName, "id")
	datedWrite := source != nil && source.Kind == "inforeg" && op == "write" && atFieldName != ""
	if !ok || source == nil || (op != "read" && !(op == "mark" && useRowID) && !datedWrite) || p.LinkedDocument != nil || p.LinkedCatalog != nil ||
		len(p.All) != 0 || len(p.Any) != 0 || p.Not != nil ||
		p.Op != "" || p.SameAs != "" || p.Value.User != "" || p.Value.UserAttr != "" ||
		p.Value.UserCard != nil || p.Value.LiteralSet || p.Value.Literal != nil || p.Value.List != nil {
		return deny, fmt.Errorf("linked_inforeg requires a read predicate, a mark predicate on a row ID or a dated information register write predicate")
	}
	if ctx.Value(linkedInfoRegisterScopeKey{}) != nil {
		return deny, fmt.Errorf("nested linked_inforeg is not supported")
	}

	key, keyOK := concreteField(source, keyName)
	if useRowID {
		key, keyOK = metadata.Field{Name: "id", RefEntity: source.Name}, true
	}
	register := lookup.GetInfoRegister(strings.TrimSpace(src.Name))
	if !keyOK || register == nil {
		return deny, fmt.Errorf("linked_inforeg requires an existing field and information register")
	}
	if atFieldName == "" && key.RefEntity == "" && key.Type != metadata.FieldTypeString {
		return deny, fmt.Errorf("linked_inforeg without at_field requires a string key, a typed reference or a row id")
	}

	var link *metadata.Field
	for i := range register.Dimensions {
		field := &register.Dimensions[i]
		if !strings.EqualFold(field.Name, strings.TrimSpace(src.Field)) || field.RefEntity == "" {
			continue
		}
		target := dc.Lookup.GetEntity(field.RefEntity)
		if target != nil && (target.Kind == metadata.KindCatalog || target.Kind == metadata.KindDocument) {
			link = field
			break
		}
	}
	if link == nil {
		return deny, fmt.Errorf("linked_inforeg field %q must be a reference dimension", src.Field)
	}

	typed := key.RefEntity != ""
	if typed && !strings.EqualFold(key.RefEntity, link.RefEntity) {
		return deny, fmt.Errorf("linked_inforeg dimension %q must reference %q", link.Name, key.RefEntity)
	}
	related := &storage.LinkedInfoRegister{Register: register, Link: *link, TypedKey: typed}
	if atFieldName != "" {
		dateField, ok := concreteField(source, atFieldName)
		if !ok || dateField.Type != metadata.FieldTypeDate || dateField.PII || dateField.ReportPII ||
			!register.Periodic || len(register.Dimensions) != 1 || !typed || key.Name == "id" {
			return deny, fmt.Errorf("linked_inforeg with at_field requires a date and a matching single reference dimension in a periodic register")
		}
		related.AtField = dateField.Name
	}
	if src.WhenMissing != nil {
		if related.AtField == "" && key.Name != "id" {
			return deny, fmt.Errorf("undated linked_inforeg when_missing requires a row id")
		}
		fallback, err := compilePolicy(*src.WhenMissing, user, source, dc.Lookup, rowLinkCompiler(
			context.WithValue(ctx, linkedInfoRegisterScopeKey{}, true), user, dc, source, op, lint))
		if err != nil {
			return deny, err
		}
		related.WhenMissing = &fallback
	}
	var account *storage.Predicate
	if src.AccountPath != "" || src.RequiredRole != "" {
		if strings.TrimSpace(src.RequiredRole) == "" || !strings.Contains(src.AccountPath, ".") || src.AtField != "" || src.WhenMissing != nil || !typed {
			return deny, fmt.Errorf("scoped linked_inforeg requires a role, account path and typed undated key")
		}
		actor := user
		if lint {
			actor = &auth.User{ID: "00000000-0000-0000-0000-000000000001"}
		} else {
			if user == nil || user.ID == "" {
				return deny, nil
			}
			found := false
			for _, r := range user.Roles {
				if r != nil && strings.EqualFold(r.Name, src.RequiredRole) {
					found = true
					break
				}
			}
			if !found {
				return deny, nil
			}
		}
		filter, err := compilePolicy(auth.RowPolicy{Field: src.AccountPath, Op: "eq", Value: auth.RowValue{User: "id"}}, actor, storage.InfoRegisterPredicateEntity(register), dc.Lookup, nil)
		if err != nil {
			return deny, err
		}
		account = &filter
	}
	if !lint {
		if dc.LinkedInfoRegisters == nil {
			return deny, fmt.Errorf("linked_inforeg storage is unavailable")
		}
		target := storage.InfoRegisterPredicateEntity(register)
		decision, err := DecideWithContext(context.WithValue(ctx, linkedInfoRegisterScopeKey{}, true),
			user, "inforeg", register.Name, "read", target, dc)
		if err != nil || !decision.Allowed {
			return deny, err
		}
		related.Scope = decision.Predicate
		if account != nil {
			if related.Scope == nil {
				related.Scope = account
			} else {
				related.Scope = &storage.Predicate{All: []storage.Predicate{*related.Scope, *account}}
			}
		}
		if related.AtField != "" {
			resolver, ok := dc.LinkedInfoRegisters.(datedInfoRegisterResolver)
			if !ok {
				return deny, fmt.Errorf("dated linked_inforeg storage is unavailable")
			}
			related.MatchAt = func(id uuid.UUID, at any) (*bool, error) {
				return resolver.LinkedInfoRegisterMatchAt(ctx, related, id, at)
			}
		} else if related.WhenMissing != nil {
			resolver, ok := dc.LinkedInfoRegisters.(optionalInfoRegisterResolver)
			if !ok {
				return deny, fmt.Errorf("optional linked_inforeg storage is unavailable")
			}
			related.MatchIfPresent = func(id uuid.UUID) (*bool, error) {
				return resolver.LinkedInfoRegisterMatchIfPresent(ctx, related, id)
			}
		} else {
			related.Match = func(id uuid.UUID) (bool, error) {
				return dc.LinkedInfoRegisters.HasLinkedInfoRegister(ctx, related, id)
			}
		}
	}
	return storage.Predicate{Field: key.Name, LinkedInfoRegister: related}, nil
}
