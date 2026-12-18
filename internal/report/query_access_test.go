package report

import (
	"context"
	"testing"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/query"
)

func TestFixedQuerySourceReadMatchesExactTablePart(t *testing.T) {
	user := &auth.User{Roles: []*auth.Role{{Name: "MRM", Permissions: auth.Permission{
		Reports: map[string][]string{"Notifications": {"run"}},
	}}}}
	r := &Report{
		Name: "Notifications",
		FixedQuerySourceRead: map[string][]string{
			"MRM": {"catalog:Notifications.Sent"},
		},
	}
	for _, tc := range []struct {
		part, denied string
	}{
		{"Sent", ""},
		{"", "Notifications"},
		{"Payloads", "Notifications"},
	} {
		if got := r.DeniedFixedQuerySource(user, []query.SourceRef{{Kind: "catalog", Name: "Notifications", TablePart: tc.part}}); got != tc.denied {
			t.Errorf("table part %q: denial %q, want %q", tc.part, got, tc.denied)
		}
	}
}

func TestRenderedQuerySourceReadIsLimitedToOutput(t *testing.T) {
	run := map[string][]string{"Deposits": {"run"}}
	r := &Report{
		Name:                    "Deposits",
		ResultProc:              "Format",
		FixedQuerySourceRead:    map[string][]string{"Cash": {"register:Deposits"}},
		RenderedQuerySourceRead: map[string][]string{"Finance": {"register:Deposits"}},
	}
	source := []query.SourceRef{{Kind: "register", Name: "Deposits"}}
	for _, tt := range []struct {
		name        string
		role        string
		permissions map[string][]string
		external    bool
		want        string
	}{
		{"rendered grant", "Finance", run, false, ""},
		{"fixed grant only", "Cash", run, false, "Deposits"},
		{"missing run", "Finance", nil, false, "Deposits"},
		{"external report", "Finance", run, true, "Deposits"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			report := *r
			report.External = tt.external
			user := &auth.User{Roles: []*auth.Role{{
				Name: tt.role, Permissions: auth.Permission{Reports: tt.permissions},
			}}}
			if got := report.DeniedOutputQuerySource(user, source); got != tt.want {
				t.Fatalf("output denial %q, want %q", got, tt.want)
			}
			if got := report.DeniedFixedQuerySource(user, source); got != "Deposits" {
				t.Fatalf("raw source denial %q, want Deposits", got)
			}
		})
	}
}

func TestFixedQueryScopeRequiresReportAndSourcePermission(t *testing.T) {
	rep := &Report{
		Name:                                "Statement",
		Params:                              []Param{{Name: "AssignedOnly", Type: "bool", Context: &ParamContext{User: "fixed_query_scope_exception"}}},
		FixedQueryReadWithoutMandatoryScope: map[string][]string{"Keeper": {"register:Lots"}},
	}
	run := map[string][]string{"Statement": {"run"}}
	read := map[string][]string{"Lots": {"read"}, "Reserves": {"read"}}
	for _, tc := range []struct {
		name, role         string
		reports, registers map[string][]string
		want               bool
	}{
		{"allowed", "Keeper", run, read, true},
		{"wrong role", "Other", run, read, false},
		{"without run", "Keeper", nil, read, false},
		{"without source read", "Keeper", run, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := &auth.User{Roles: []*auth.Role{{Name: tc.role, Permissions: auth.Permission{Reports: tc.reports, Registers: tc.registers}}}}
			ctx := auth.ContextWithUser(context.Background(), user)
			sources := rep.fixedQueryScopeExceptions(user)
			if sources["register:lots"] != tc.want || sources["register:reserves"] {
				t.Fatalf("unexpected exception sources: %#v", sources)
			}
			bound, err := ResolveContextParams(ctx, rep, map[string]any{"assignedonly": !tc.want}, nil, nil)
			if err != nil || len(bound) != 1 || bound["AssignedOnly"] != tc.want {
				t.Fatalf("unexpected trusted scope: %#v, %v", bound, err)
			}
		})
	}
	noGuard := *rep
	noGuard.Params = nil
	if err := ValidateContextParams(&noGuard, nil); err == nil {
		t.Fatal("configured scope exception accepted without a trusted binding")
	}
	external := *rep
	external.External = true
	user := &auth.User{Roles: []*auth.Role{{Name: "Keeper", Permissions: auth.Permission{Reports: run, Registers: read}}}}
	if len(noGuard.fixedQueryScopeExceptions(user)) != 0 {
		t.Fatal("report without a trusted binding obtained a query exception")
	}
	if len(external.fixedQueryScopeExceptions(user)) != 0 {
		t.Fatal("external report obtained a fixed query exception")
	}
}
