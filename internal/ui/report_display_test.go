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
	entitled := resultDisplayContext(ctx, rep, "Render")
	if size(entitled) != 1 || size(ctx) != 0 {
		t.Fatal("display scope")
	}
	if size(resultDisplayContext(entitled, rep, "Write")) != 0 {
		t.Fatal("wrong procedure")
	}
	rep.External = true
	if size(resultDisplayContext(entitled, rep, "Render")) != 0 {
		t.Fatal("external")
	}
	rep.External = false
	u.Roles[0].Name = "Other"
	if size(resultDisplayContext(ctx, rep, "Render")) != 0 {
		t.Fatal("wrong role")
	}
	u.Roles[0].Name = "Finance"
	u.Roles[0].Permissions.Reports = nil
	if size(resultDisplayContext(ctx, rep, "Render")) != 0 {
		t.Fatal("no run")
	}
}
