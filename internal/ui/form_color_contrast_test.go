package ui

import (
	"testing"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
)

func TestFormColorContrastOnlyForConfiguredRoles(t *testing.T) {
	cfg := Config{
		FormColorContrastByRole: map[string]float64{"ОператорКЦ": 1.5, "Senior": 1.2},
		FormColorDocMultiplier:  map[string]float64{"А_Звонок": 1.5},
	}
	call := &metadata.Entity{Name: "А_Звонок", Kind: metadata.KindDocument}
	other := &auth.Role{Name: "Other"}
	operator := &auth.Role{Name: "операторкц"}
	senior := &auth.Role{Name: "Senior"}
	for _, user := range []*auth.User{nil, {IsAdmin: true}, {Roles: []*auth.Role{other}}} {
		if got := formColorContrastFactor(user, cfg, "page-managed-form", call); got != 1 {
			t.Fatalf("unexpected contrast for another profile: %g", got)
		}
	}
	mixed := &auth.User{Roles: []*auth.Role{senior, other, operator}}
	for _, test := range []struct {
		page   string
		entity *metadata.Entity
		want   float64
	}{
		{"page-managed-form", call, 2.25},
		{"page-managed-form", &metadata.Entity{Name: "А_Заявка", Kind: metadata.KindDocument}, 1.5},
		{"page-managed-form", &metadata.Entity{Name: "А_Задача", Kind: metadata.KindDocument}, 1.5},
		{"page-list", call, 1.5},
		{"page-managed-form", nil, 1.5},
	} {
		if got := formColorContrastFactor(mixed, cfg, test.page, test.entity); got != test.want {
			t.Fatalf("%s contrast for %v = %g, want %g", test.page, test.entity, got, test.want)
		}
	}
}
