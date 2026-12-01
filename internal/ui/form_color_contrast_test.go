package ui

import (
	"strings"
	"testing"

	"github.com/ivantit66/onebase/internal/auth"
)

func TestFormColorContrastOnlyForConfiguredRoles(t *testing.T) {
	byRole := map[string]float64{"ОператорКЦ": 1.5, "Senior": 1.2}
	other := &auth.Role{Name: "Other"}
	operator := &auth.Role{Name: "операторкц"}
	senior := &auth.Role{Name: "Senior"}
	for _, user := range []*auth.User{nil, {IsAdmin: true}, {Roles: []*auth.Role{other}}} {
		if got := formColorContrastCSS(user, byRole); got != "" {
			t.Fatalf("unexpected contrast for another profile: %q", got)
		}
	}
	mixed := &auth.User{Roles: []*auth.Role{senior, other, operator}}
	css := string(formColorContrastCSS(mixed, byRole))
	for _, expected := range []string{"--ob-form-color-contrast:1.5", "--ob-form-panel-background", "--ob-field-border", "--ob-th-border", " / alpha)"} {
		if !strings.Contains(css, expected) {
			t.Errorf("missing style %q", expected)
		}
	}
}
