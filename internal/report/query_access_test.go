package report

import (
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
