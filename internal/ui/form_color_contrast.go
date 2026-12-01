package ui

import (
	"html/template"
	"math"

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

func formColorContrastFactor(user *auth.User, cfg Config, page string, entity *metadata.Entity) float64 {
	factor := 1.0
	for role, value := range cfg.FormColorContrastByRole {
		if value > factor && auth.RoleScopeMatches(user, []string{role}, nil, false) {
			factor = value
		}
	}
	if factor > 1 && page == "page-managed-form" && entity != nil && entity.Kind == metadata.KindDocument {
		if multiplier := cfg.FormColorDocMultiplier[entity.Name]; multiplier > 1 && factor <= math.MaxFloat64/multiplier {
			factor *= multiplier
		}
	}
	return factor
}
