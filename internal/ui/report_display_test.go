package ui

import (
	"context"
	"testing"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/report"
)

func TestResultDisplayScope(t *testing.T) {
	rep := &report.Report{Name: "Period", ResultProc: "Render", ResultDisplayFields: map[string][]string{"Finance": {"document.Order.Customer"}}}
	u := &auth.User{Roles: []*auth.Role{{Name: "Finance", Permissions: auth.Permission{Reports: map[string][]string{"Period": {"run"}}}}}}
	ctx := auth.ContextWithUser(context.Background(), u)
	size := func(ctx context.Context) int { f, _ := ctx.Value(resultDisplayKey{}).([]string); return len(f) }
	entitled := resultDisplayContext(ctx, rep, "Render", nil)
	if size(entitled) != 1 || size(ctx) != 0 {
		t.Fatal("display scope")
	}
	if size(resultDisplayContext(entitled, rep, "Write", nil)) != 0 {
		t.Fatal("wrong procedure")
	}
	rep.External = true
	if size(resultDisplayContext(entitled, rep, "Render", nil)) != 0 {
		t.Fatal("external")
	}
	rep.External = false
	u.Roles[0].Name = "Other"
	if size(resultDisplayContext(ctx, rep, "Render", nil)) != 0 {
		t.Fatal("wrong role")
	}
	u.Roles[0].Name = "Finance"
	u.Roles[0].Permissions.Reports = nil
	if size(resultDisplayContext(ctx, rep, "Render", nil)) != 0 {
		t.Fatal("no run")
	}
}

func TestResultDisplayDisclosure(t *testing.T) {
	rep := &report.Report{Name: "Period", ResultProc: "Render", ResultDisplayFields: map[string][]string{"Finance": {"document.Order.Address"}}, ResultDisplayDisclosure: &report.DisplayDisclosure{Role: "Finance", Flags: []string{"details", "address"}, ExcludeIfSet: []string{"variant", "builder"}, Fields: []string{"document.Order.Address"}}}
	user := &auth.User{Roles: []*auth.Role{{Name: "Finance", Permissions: auth.Permission{Reports: map[string][]string{"Period": {"run"}}}}}}
	ctx := auth.ContextWithUser(context.Background(), user)
	args := map[string]any{"details": true, "address": true}
	entitled := resultDisplayContext(ctx, rep, "Render", args)
	check := func(c context.Context, n int) {
		t.Helper()
		if len(c.Value(disclosureKey{}).([]string)) != n {
			t.Fatal("unexpected disclosure")
		}
	}
	check(entitled, 1)
	for _, k := range []string{"details", "address", "variant", "builder"} {
		bad := map[string]any{"details": true, "address": true}
		if k == "variant" || k == "builder" {
			bad[k] = "other"
		} else {
			bad[k] = false
		}
		check(resultDisplayContext(entitled, rep, "Render", bad), 0)
	}
	check(resultDisplayContext(entitled, rep, "Render", nil), 0)
	check(resultDisplayContext(entitled, rep, "Other", args), 0)
	rep.External = true
	check(resultDisplayContext(entitled, rep, "Render", args), 0)
	rep.External = false
	user.Roles[0].Name = "Other"
	check(resultDisplayContext(entitled, rep, "Render", args), 0)
}
