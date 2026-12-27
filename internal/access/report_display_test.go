package access_test

import (
	"testing"

	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
)

func TestResultDisplayPlan(t *testing.T) {
	meta := &metadata.Entity{Name: "Orders", Kind: metadata.KindDocument, Fields: []metadata.Field{
		{Name: "Customer", Type: metadata.FieldTypeString, ReportPII: true},
		{Name: "Phone", Type: metadata.FieldTypeString, PII: true},
	}}
	lookup := func(_, _ string) *metadata.Entity { return meta }
	u := &auth.User{Roles: []*auth.Role{{Permissions: auth.Permission{Documents: map[string][]string{"Orders": {"read"}}}}}}
	allowed := []string{"document.Orders.Customer"}
	const key = "Д.Ссылка КАК КлючСтроки, "
	const customer = "Д.Customer КАК ПечатьCustomer"
	for _, tc := range []struct {
		name, cols string
		user       *auth.User
		fields     []string
		ok         bool
	}{
		{"customer", key + customer, u, allowed, true},
		{"no-key", customer, u, allowed, false},
		{"regular", key + customer, u, nil, false},
		{"alias", key + "Д.Customer КАК Customer", u, allowed, false},
		{"no-read", key + customer, &auth.User{}, allowed, false},
		{"other-document", key + customer, u, []string{"document.Other.Customer"}, false},
		{"other-field", key + customer + ", Д.Phone КАК ПечатьPhone", u, allowed, false},
		{"role-mask", key + "Д.Phone КАК ПечатьPhone", u, []string{"document.Orders.Phone"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := query.Compile("ВЫБРАТЬ "+tc.cols+" ИЗ Документ.Orders КАК Д", query.CompileOpts{Entities: []*metadata.Entity{meta}})
			if err != nil {
				t.Fatal(err)
			}
			if access.ReportOutputQueryMaskPlan(tc.user, r, lookup).Empty() {
				t.Fatal("missing default protection")
			}
			p := access.ResultDisplayPlan(tc.user, r, lookup, tc.fields, nil)
			if p.Empty() != tc.ok {
				t.Fatalf("plan=%+v sources=%+v cols=%+v", p, r.Sources, r.Projection.Columns)
			}
		})
	}
}

func TestResultDisplayDisclosureProjection(t *testing.T) {
	meta := &metadata.Entity{Name: "Orders", Kind: metadata.KindDocument, Fields: []metadata.Field{{Name: "Address", Type: metadata.FieldTypeString, PII: true}, {Name: "Phone", Type: metadata.FieldTypeString, PII: true}}}
	lookup := func(string, string) *metadata.Entity { return meta }
	u := &auth.User{Roles: []*auth.Role{{Permissions: auth.Permission{Documents: map[string][]string{"Orders": {"read"}}}}}}
	names := []string{"document.Orders.Address", "document.Orders.Phone"}
	r, err := query.Compile("ВЫБРАТЬ Д.Ссылка КАК КлючСтроки, Д.Address КАК ПечатьAddress, Д.Phone КАК ПечатьPhone ИЗ Документ.Orders КАК Д", query.CompileOpts{Entities: []*metadata.Entity{meta}})
	if err != nil {
		t.Fatal(err)
	}
	p := access.ResultDisplayPlan(u, r, lookup, names, names[:1])
	if p.Denied != "" || p.MasksColumn("ПечатьAddress") || !p.MasksColumn("ПечатьPhone") {
		t.Fatalf("%+v", p)
	}
	if access.ResultDisplayPlan(u, r, lookup, names, nil).Empty() || access.ResultDisplayPlan(u, r, lookup, names[:1], names).Empty() {
		t.Fatal("unexpected disclosure")
	}
}
