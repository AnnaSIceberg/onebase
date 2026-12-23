package access

import (
	"context"
	"testing"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
)

func TestPickerReadScope(t *testing.T) {
	item := &metadata.Entity{Name: "Item", Kind: metadata.KindCatalog, Fields: []metadata.Field{{Name: "Direction", Type: metadata.FieldTypeString}}}
	rule := func(text string) auth.RowPolicy {
		return auth.RowPolicy{Field: "Direction", Op: "eq", Value: auth.RowValue{Literal: text}}
	}
	ordinary := auth.RowAccess{Catalogs: map[string]auth.RowPolicies{"Item": {"read": rule("ordinary"), "write": rule("ordinary")}}}
	lookup := scopedLookup{entities: map[string]*metadata.Entity{"Item": item}, scope: &auth.MandatoryRowAccess{Rules: ordinary}}
	dc := DecisionContext{Lookup: lookup}
	role := &auth.Role{Name: "Manager", Permissions: auth.Permission{Catalogs: map[string][]string{"Item": {"read", "write"}}}}
	user := &auth.User{ID: "first", Roles: []*auth.Role{role}}
	other := &auth.User{ID: "second", Roles: user.Roles}
	plain := auth.ContextWithUser(context.Background(), user)
	rules := auth.RowAccess{Catalogs: map[string]auth.RowPolicies{"Item": {"read": rule("picker"), "write": rule("picker")}}}
	doc := &metadata.Entity{Name: "Order", Kind: metadata.KindDocument}
	cfg := &auth.MandatoryRowAccess{PickerReads: []auth.PickerReadScope{{Document: "Order", Field: "Kind", Value: "Sale", Roles: []string{"Shop"}, SaveHookRoles: []string{"Manager"}, Choice: rules}}}
	combined := &auth.User{ID: user.ID, Roles: []*auth.Role{role, {Name: "Shop"}}}
	sale := map[string]any{"Kind": "Sale"}
	both := auth.ContextWithUser(context.Background(), combined)
	shopOnly := &auth.User{ID: "solo", Roles: []*auth.Role{{Name: "Shop"}}}
	if cfg.PickerReads[0].AllowsActor(shopOnly) || cfg.PickerReads[0].AllowsActor(user) || !cfg.PickerReads[0].AllowsActor(combined) {
		t.Fatal("picker must require both roles")
	}
	hook := WithDocumentHookReads(both, cfg, doc, sale)
	bound := WithPickerReadScope(plain, rules)
	for _, tc := range []struct {
		name     string
		ctx      context.Context
		actor    *auth.User
		op, want string
	}{
		{"ordinary", plain, user, "read", "ordinary"},
		{"hook", hook, combined, "read", "picker"},
		{"normalized", WithDocumentHookReads(both, cfg, doc, map[string]any{"kind": "Sale"}), combined, "read", "picker"},
		{"conflict", WithDocumentHookReads(both, cfg, doc, map[string]any{"Kind": "Sale", "kind": "Return"}), combined, "read", "ordinary"},
		{"hook write", hook, combined, "write", "ordinary"},
		{"outside hook", both, combined, "read", "ordinary"},
		{"no extra role", WithDocumentHookReads(plain, cfg, doc, sale), user, "read", "ordinary"},
		{"nested save", WithDocumentHookReads(hook, cfg, doc, nil), combined, "read", "ordinary"},
		{"other operation", WithDocumentHookReads(both, cfg, doc, map[string]any{"Kind": "Return"}), combined, "read", "ordinary"},
		{"other document", WithDocumentHookReads(both, cfg, &metadata.Entity{Name: "Other", Kind: metadata.KindDocument}, sale), combined, "read", "ordinary"},
		{"other hook actor", auth.ContextWithUser(hook, other), other, "read", "ordinary"},
		{"picker", bound, user, "read", "picker"},
		{"write", bound, user, "write", "ordinary"},
		{"other actor", auth.ContextWithUser(bound, other), other, "read", "ordinary"},
		{"enforced", WithMandatoryReadEnforcement(bound, []string{"Manager"}), user, "read", "ordinary"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := DecideWithContext(tc.ctx, tc.actor, "catalog", "Item", tc.op, item, dc)
			if err != nil || !d.Allowed || d.Unrestricted || d.Predicate == nil || d.Predicate.Value != tc.want {
				t.Fatalf("%+v %v", d.Predicate, err)
			}
		})
	}
	denied := &auth.User{ID: user.ID, Roles: []*auth.Role{{Name: "Manager"}}}
	d, err := DecideWithContext(bound, denied, "catalog", "Item", "read", item, dc)
	if err != nil || d.Allowed {
		t.Fatalf("no grant: %+v %v", d, err)
	}
	role.Permissions.RowAccess = auth.RowAccess{Catalogs: map[string]auth.RowPolicies{"Item": {"read": rule("role")}}}
	d, err = DecideWithContext(bound, user, "catalog", "Item", "read", item, dc)
	if err != nil || d.Predicate == nil || len(d.Predicate.All) != 2 {
		t.Fatalf("role restriction lost: %+v %v", d, err)
	}
}
