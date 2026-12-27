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

func TestTablePartReferenceAllowsDatedInformationRegister(t *testing.T) {
	master := &metadata.Entity{Name: "Master", Kind: metadata.KindCatalog}
	masterField := metadata.Field{Name: "Master", Type: "reference:Master", RefEntity: master.Name}
	fine := &metadata.Entity{Name: "Fine", Kind: metadata.KindDocument,
		Fields: []metadata.Field{
			masterField, {Name: "Date", Type: metadata.FieldTypeDate}, {Name: "MasterKey", Type: metadata.FieldTypeString},
		}}
	repayment := &metadata.Entity{Name: "Repayment", Kind: metadata.KindDocument,
		TableParts: []metadata.TablePart{{Name: "Fines", Fields: []metadata.Field{
			{Name: "Fine", Type: "reference:Fine", RefEntity: fine.Name},
			masterField, {Name: "Date", Type: metadata.FieldTypeDate},
		}}}}
	assignment := &metadata.InfoRegister{Name: "Assignments", Periodic: true, Dimensions: []metadata.Field{masterField}}
	lookup := registerLinksLookup{
		scopedLookup: scopedLookup{entities: map[string]*metadata.Entity{master.Name: master, fine.Name: fine}},
		register:     assignment,
	}
	history := auth.RowPolicy{Field: masterField.Name, LinkedInfoRegister: &auth.RowLinkedInfoRegister{
		Name: assignment.Name, Field: masterField.Name, AtField: "Date",
	}}
	fineScope := auth.RowPolicy{Field: "Fine", ReferenceWhere: &history}
	policy := auth.RowPolicy{TablePart: &auth.RowTablePart{Name: "Fines", Where: &fineScope}}
	if err := ValidatePolicyWithLookup(policy, repayment, lookup); err != nil {
		t.Fatal(err)
	}
	policy.TablePart.Where = &history
	if err := ValidatePolicyWithLookup(policy, repayment, lookup); err == nil {
		t.Fatal("accepted a dated register directly on the table-part row")
	}
	policy.TablePart.Where = &fineScope
	history.Field = "MasterKey"
	history.LinkedInfoRegister.AtField = ""
	if err := ValidatePolicyWithLookup(policy, repayment, lookup); err == nil {
		t.Fatal("accepted an undated register inside the table part")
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

func TestDatedLinkedInfoRegisterAllowsInfoRegisterWrite(t *testing.T) {
	master := &metadata.Entity{Name: "Master", Kind: metadata.KindCatalog}
	key := metadata.Field{Name: "Master", RefEntity: master.Name}
	history := &metadata.InfoRegister{Name: "Assignments", Periodic: true, Dimensions: []metadata.Field{key}}
	shifts := &metadata.InfoRegister{Name: "Shifts", Dimensions: []metadata.Field{
		key, {Name: "Day", Type: metadata.FieldTypeDate},
	}}
	source := storage.InfoRegisterPredicateEntity(shifts)
	lookup := registerLinksLookup{
		scopedLookup: scopedLookup{entities: map[string]*metadata.Entity{master.Name: master}},
		register:     history,
	}
	decision := DecisionContext{Lookup: lookup}
	policy := auth.RowPolicy{Field: key.Name, LinkedInfoRegister: &auth.RowLinkedInfoRegister{
		Name: history.Name, Field: key.Name, AtField: "Day",
	}}
	if _, err := compileInfoRegisterLink(t.Context(), lintUser(), decision, "write", true, policy, source); err != nil {
		t.Fatalf("dated register write policy: %v", err)
	}
	if _, err := compileInfoRegisterLink(t.Context(), lintUser(), decision, "delete", true, policy, source); err == nil {
		t.Fatal("accepted dated link for delete")
	}
	policy.LinkedInfoRegister.AtField = ""
	if _, err := compileInfoRegisterLink(t.Context(), lintUser(), decision, "write", true, policy, source); err == nil {
		t.Fatal("accepted undated link for write")
	}
}

func TestLinkedAssignmentNeedsRoleAndAccount(t *testing.T) {
	owner := &metadata.Entity{Name: "Employee", Kind: metadata.KindCatalog, Fields: []metadata.Field{{Name: "Account", Type: metadata.FieldTypeString}}}
	stock := &metadata.Entity{Name: "Stock", Kind: metadata.KindCatalog}
	reg := &metadata.InfoRegister{Name: "Assignments", Dimensions: []metadata.Field{
		{Name: "Employee", Type: metadata.FieldTypeString, RefEntity: owner.Name},
		{Name: "Stock", Type: metadata.FieldTypeString, RefEntity: stock.Name},
	}}
	scope := auth.RowPolicy{Field: "id", LinkedInfoRegister: &auth.RowLinkedInfoRegister{Name: reg.Name, Field: "Stock", AccountPath: "Employee.Account", RequiredRole: "Seller"}}
	lookup := registerLinksLookup{scopedLookup: scopedLookup{entities: map[string]*metadata.Entity{stock.Name: stock, owner.Name: owner}}, register: reg}
	role := &auth.Role{Name: "Clerk", Permissions: auth.Permission{InfoRegs: map[string][]string{reg.Name: {"read"}}}}
	actor := &auth.User{ID: uuid.NewString(), Roles: []*auth.Role{role}}
	dc := DecisionContext{Lookup: lookup, LinkedInfoRegisters: &storage.DB{}}
	compile := func() (storage.Predicate, error) {
		return compileInfoRegisterLink(t.Context(), actor, dc, "read", false, scope, stock)
	}
	if p, e := compile(); e != nil || !p.Deny {
		t.Fatalf("missing role: %+v %v", p, e)
	}
	actor.Roles = append(actor.Roles, &auth.Role{Name: "Seller"})
	p, e := compile()
	if e != nil || p.LinkedInfoRegister == nil || p.LinkedInfoRegister.Scope == nil {
		t.Fatalf("assignment scope: %+v %v", p, e)
	}
	sql, args, _, err := storage.PredicateSQL(storage.SQLiteDialect{}, stock, &p, 1)
	if err != nil || len(args) != 1 || args[0] != actor.ID {
		t.Fatalf("account: %s %v %v", sql, args, err)
	}
	scope.LinkedInfoRegister.AccountPath = "Employee.Missing"
	if _, err := compile(); err == nil {
		t.Fatal("accepted invalid account path")
	}
}

func TestUnlessRolesNarrowsBranch(t *testing.T) {
	entity := &metadata.Entity{Name: "Order", Kind: metadata.KindDocument, Fields: []metadata.Field{{Name: "Direction", Type: metadata.FieldTypeString}}}
	policy := auth.RowPolicy{UnlessRoles: []string{"Clerk"}, All: []auth.RowPolicy{{Field: "Direction", Op: "eq", Value: auth.RowValue{Literal: "own"}}}}
	actor := &auth.User{Roles: []*auth.Role{{Name: "Observer"}}}
	if p, err := compilePolicy(policy, actor, entity, nil, nil); err != nil || len(p.All) != 1 {
		t.Fatalf("original direction filter: %+v %v", p, err)
	}
	policy.RequireAnyRole = []string{"Clerk", "Min"}
	if p, err := compilePolicy(policy, actor, entity, nil, nil); err != nil || !p.Deny {
		t.Fatalf("missing role: %+v %v", p, err)
	}
	actor.Roles = append(actor.Roles, &auth.Role{Name: "Min"})
	if p, err := compilePolicy(policy, actor, entity, nil, nil); err != nil || len(p.All) != 1 {
		t.Fatalf("eligible role: %+v %v", p, err)
	}
	actor.Roles = append(actor.Roles, &auth.Role{Name: "Clerk"})
	if p, err := compilePolicy(policy, actor, entity, nil, nil); err != nil || !p.Deny {
		t.Fatalf("excluded role: %+v %v", p, err)
	}
}
