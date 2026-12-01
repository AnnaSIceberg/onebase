package access

import (
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

type registerLinksLookup struct {
	scopedLookup
	register *metadata.InfoRegister
}

func (l registerLinksLookup) GetInfoRegister(name string) *metadata.InfoRegister {
	if name == l.register.Name {
		return l.register
	}
	return nil
}

func TestLinkedInfoRegisterRequiresReadAndScope(t *testing.T) {
	file := &metadata.Entity{Name: "Photo", Kind: metadata.KindCatalog,
		Fields: []metadata.Field{{Name: "MessageKey", Type: metadata.FieldTypeString}}}
	message := &metadata.Entity{Name: "Message", Kind: metadata.KindCatalog}
	linked := &metadata.InfoRegister{Name: "PhotoLinks", Dimensions: []metadata.Field{
		{Name: "Message", Type: metadata.FieldTypeString, RefEntity: message.Name},
		{Name: "Direction", Type: metadata.FieldTypeString},
	}}
	rule := auth.RowPolicy{Field: "MessageKey", LinkedInfoRegister: &auth.RowLinkedInfoRegister{
		Name: linked.Name, Field: "Message",
	}}
	lookup := registerLinksLookup{
		scopedLookup: scopedLookup{
			entities: map[string]*metadata.Entity{file.Name: file, message.Name: message},
			scope: &auth.MandatoryRowAccess{Rules: auth.RowAccess{
				Catalogs: map[string]auth.RowPolicies{file.Name: {"read": rule}},
				InfoRegs: map[string]auth.RowPolicies{linked.Name: {"read": {
					Field: "Direction", Op: "eq", Value: auth.RowValue{Literal: "own"},
				}}},
			}},
		},
		register: linked,
	}
	if err := ValidatePolicyWithLookup(rule, file, lookup); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []auth.RowPolicy{
		{Field: "MissingKey", LinkedInfoRegister: rule.LinkedInfoRegister},
		{Field: rule.Field, LinkedInfoRegister: &auth.RowLinkedInfoRegister{Name: linked.Name, Field: "Direction"}},
		{Field: rule.Field, LinkedInfoRegister: &auth.RowLinkedInfoRegister{Name: "Missing", Field: "Message"}},
	} {
		if err := ValidatePolicyWithLookup(bad, file, lookup); err == nil {
			t.Fatalf("invalid linked register rule accepted: %+v", bad)
		}
	}
	role := &auth.Role{Name: "Inspector", Permissions: auth.Permission{Catalogs: map[string][]string{file.Name: {"read"}}}}
	actor := &auth.User{ID: uuid.NewString(), Roles: []*auth.Role{role}}
	dc := DecisionContext{Lookup: lookup, LinkedInfoRegisters: &storage.DB{}}
	result, err := DecideWithContext(t.Context(), actor, "catalog", file.Name, "read", file, dc)
	if err != nil || result.Predicate == nil || !result.Predicate.Deny {
		t.Fatalf("missing register permission allowed row predicate: %+v, %v", result, err)
	}

	role.Permissions.InfoRegs = map[string][]string{linked.Name: {"read"}}
	result, err = DecideWithContext(t.Context(), actor, "catalog", file.Name, "read", file, dc)
	if err != nil || result.Predicate == nil || result.Predicate.LinkedInfoRegister == nil {
		t.Fatalf("expected bound register scope: %+v, %v", result, err)
	}
	link := result.Predicate.LinkedInfoRegister
	if link.Register != linked || link.Link.Name != "Message" || link.Scope == nil ||
		link.Scope.Field != "Direction" || link.Scope.Value != "own" {
		t.Fatalf("register predicate scope = %+v", link)
	}
}

func TestLinkedInfoRegisterValidatesTypedRowID(t *testing.T) {
	house := &metadata.Entity{Name: "House", Kind: metadata.KindCatalog}
	street := &metadata.Entity{Name: "Street", Kind: metadata.KindCatalog}
	register := &metadata.InfoRegister{Name: "HouseAddresses", Dimensions: []metadata.Field{
		{Name: "House", RefEntity: house.Name},
		{Name: "Street", RefEntity: street.Name},
	}}
	lookup := registerLinksLookup{
		scopedLookup: scopedLookup{entities: map[string]*metadata.Entity{house.Name: house, street.Name: street}},
		register:     register,
	}
	policy := auth.RowPolicy{Field: "id", LinkedInfoRegister: &auth.RowLinkedInfoRegister{
		Name: register.Name, Field: "House",
	}}
	if err := ValidatePolicyWithLookup(policy, house, lookup); err != nil {
		t.Fatal(err)
	}
	decision := DecisionContext{Lookup: lookup}
	if _, err := compileInfoRegisterLink(t.Context(), lintUser(), decision, "mark", true, policy, house); err != nil {
		t.Fatalf("mark should accept an immutable row ID: %v", err)
	}
	policy.LinkedInfoRegister.Field = "Street"
	if err := ValidatePolicyWithLookup(policy, house, lookup); err == nil {
		t.Fatal("linked register accepted a dimension that refers to a different catalog")
	}
}
