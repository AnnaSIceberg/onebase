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

type linkedInfoRegisterLookup interface {
	GetInfoRegister(string) *metadata.InfoRegister
}

type linkedInfoRegisterScopeKey struct{}

func compileInfoRegisterLink(ctx context.Context, user *auth.User, dc DecisionContext, op string, lint bool, p auth.RowPolicy, source *metadata.Entity) (storage.Predicate, error) {
	deny := storage.Predicate{Deny: true}
	lookup, ok := dc.Lookup.(linkedInfoRegisterLookup)
	if !ok || source == nil || op != "read" || p.LinkedDocument != nil || p.TablePart != nil ||
		len(p.All) != 0 || len(p.Any) != 0 || p.Not != nil ||
		p.Op != "" || p.SameAs != "" || p.Value.User != "" || p.Value.UserAttr != "" ||
		p.Value.UserCard != nil || p.Value.LiteralSet || p.Value.Literal != nil || p.Value.List != nil {
		return deny, fmt.Errorf("linked_inforeg requires a read predicate on one string field")
	}
	if ctx.Value(linkedInfoRegisterScopeKey{}) != nil {
		return deny, fmt.Errorf("nested linked_inforeg is not supported")
	}

	var key *metadata.Field
	for i := range source.Fields {
		f := &source.Fields[i]
		if strings.EqualFold(f.Name, strings.TrimSpace(p.Field)) && f.Type == metadata.FieldTypeString && f.RefEntity == "" {
			key = f
			break
		}
	}
	src := p.LinkedInfoRegister
	register := lookup.GetInfoRegister(strings.TrimSpace(src.Name))
	if key == nil || register == nil {
		return deny, fmt.Errorf("linked_inforeg requires a string field and an information register")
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

	related := &storage.LinkedInfoRegister{Register: register, Link: *link}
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
		related.Match = func(id uuid.UUID) (bool, error) {
			return dc.LinkedInfoRegisters.HasLinkedInfoRegister(ctx, related, id)
		}
	}
	return storage.Predicate{Field: key.Name, LinkedInfoRegister: related}, nil
}
