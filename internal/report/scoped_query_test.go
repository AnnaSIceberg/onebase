package report

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"

	"github.com/ivantit66/onebase/internal/auth"
)

func TestScopedQueryContext(t *testing.T) {
	const text = "SELECT Product FROM Stock"
	rules := auth.RowAccess{Catalogs: map[string]auth.RowPolicies{"Product": {"read": {Field: "active", Op: "eq", Value: auth.RowValue{Literal: true}}}}}
	cfg := &auth.MandatoryRowAccess{ExceptRoles: []string{"Other"}, ReportReads: []auth.ReportReadScope{{Report: "Stock", QuerySHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(text))), Roles: []string{"Viewer"}, Rules: rules}}}
	for _, tc := range []struct {
		name, variant string
		allow         bool
	}{
		{"base", "", true}, {"layout", "Layout", true}, {"other query", "Alternate", false}, {"unknown", "Unknown", false},
		{"no run", "", false}, {"wrong role", "", false}, {"external", "", false}, {"modified", "", false}, {"other report", "", false}, {"exempt", "", false}, {"missing actor", "", false},
		{"unrelated catalog role", "", true}, {"combined roles", "", false}, {"combined with modified query", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			role := &auth.Role{Name: "Viewer", Permissions: auth.Permission{Reports: map[string][]string{"Stock": {"run"}, "Other": {"run"}}}}
			u := &auth.User{ID: "viewer", Roles: []*auth.Role{role}}
			r := &Report{Name: "Stock", Query: text, ResultProc: "Render", Variants: []ReportVariant{{Name: "Layout"}, {Name: "Alternate", Query: "SELECT X FROM Y"}}}
			r.FixedQueryCatalogScopeExceptions = map[string][]string{"Keeper": {"Masters"}}
			switch tc.name {
			case "combined roles", "combined with modified query":
				u.Roles = append(u.Roles, &auth.Role{Name: "Keeper"})
				if tc.name == "combined with modified query" {
					r.Query += " changed"
				}
			case "no run":
				role.Permissions.Reports = nil
			case "wrong role":
				role.Name = "Another"
			case "external":
				r.External = true
			case "modified":
				r.Query += " changed"
			case "other report":
				r.Name = "Other"
			case "exempt":
				u.Roles = append(u.Roles, &auth.Role{Name: "Other"})
			case "missing actor":
				u.ID = ""
			}
			ctx := auth.ContextWithUser(context.Background(), u)
			if got := r.ScopedQueryContext(ctx, tc.variant, cfg) != ctx; got != tc.allow {
				t.Fatalf("scope %v, want %v", got, tc.allow)
			}
		})
	}
}
