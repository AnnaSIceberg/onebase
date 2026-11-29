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
