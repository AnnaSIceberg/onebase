package ui

import (
	"html/template"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/csssafe"
	"github.com/ivantit66/onebase/internal/metadata"
)

func formPanelBackground(el *metadata.FormElement) template.CSS {
	color := csssafe.Color(el.Background)
	if color == "" {
		return ""
	}
	return template.CSS("background:" + color + ";--ob-form-panel-background:" + color + ";") //nolint:gosec // G203: csssafe.Color validates the value.
}

func formGroupBorderColor(el *metadata.FormElement) template.CSS {
	color := csssafe.Color(el.BorderColor)
	if color == "" {
		return ""
	}
	return template.CSS("border-color:" + color + ";") //nolint:gosec // G203: csssafe.Color validates the value.
}

func formColorContrastFactor(user *auth.User, byRole map[string]float64) float64 {
	factor := 1.0
	for role, value := range byRole {
		if value > factor && auth.RoleScopeMatches(user, []string{role}, nil, false) {
			factor = value
		}
	}
	return factor
}
