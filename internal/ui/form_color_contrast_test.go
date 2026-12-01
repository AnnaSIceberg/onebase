package ui

import (
	"testing"

	"github.com/ivantit66/onebase/internal/auth"
)

func TestFormColorContrastOnlyForConfiguredRoles(t *testing.T) {
	byRole := map[string]float64{"ОператорКЦ": 1.5, "Senior": 1.2}
	other := &auth.Role{Name: "Other"}
	operator := &auth.Role{Name: "операторкц"}
	senior := &auth.Role{Name: "Senior"}
	for _, user := range []*auth.User{nil, {IsAdmin: true}, {Roles: []*auth.Role{other}}} {
		if got := formColorContrastFactor(user, byRole); got != 1 {
			t.Fatalf("unexpected contrast for another profile: %g", got)
		}
	}
	mixed := &auth.User{Roles: []*auth.Role{senior, other, operator}}
	if got := formColorContrastFactor(mixed, byRole); got != 1.5 {
		t.Fatalf("mixed profile contrast = %g, want 1.5", got)
	}
}
