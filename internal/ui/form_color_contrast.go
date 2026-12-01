package ui

import (
	"html/template"
	"strconv"
	"strings"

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

func formColorContrastCSS(user *auth.User, byRole map[string]float64) template.CSS {
	factor := 1.0
	for role, value := range byRole {
		if value > factor && auth.RoleScopeMatches(user, []string{role}, nil, false) {
			factor = value
		}
	}
	if factor == 1 {
		return ""
	}

	// Relative sRGB: keep alpha and multiply each channel's distance from white.
	// Browsers without relative colors keep the original palette.
	const channels = "clamp(0,calc(1 - (1 - r) * var(--ob-form-color-contrast)),1) " +
		"clamp(0,calc(1 - (1 - g) * var(--ob-form-color-contrast)),1) " +
		"clamp(0,calc(1 - (1 - b) * var(--ob-form-color-contrast)),1)"
	var css strings.Builder
	css.WriteString("@supports (color:color(from white srgb r g b)){:root{--ob-form-color-contrast:")
	css.WriteString(strconv.FormatFloat(factor, 'g', -1, 64))
	css.WriteString("}#main-form{--ob-form-standard-border:color(from #e2e8f0 srgb " + channels + " / alpha)}")
	for _, rule := range []struct {
		selector, property, source string
	}{
		{`[style*="--ob-form-panel-background:"]`, "background", "--ob-form-panel-background"},
		{`body .form-group.ob-field-border input:not([type=checkbox]):not([type=radio]),body .form-group.ob-field-border select,body .form-group.ob-field-border textarea`, "border-color", "--ob-field-border"},
		{`body .ob-grid.ob-th-bg .slick-header-columns,body .ob-grid.ob-th-bg .slick-header-column,body .tp-table.ob-th-bg th`, "background", "--ob-th-bg"},
		{`body .ob-grid.ob-th-border .slick-header-columns,body .tp-table.ob-th-border th`, "border-bottom-color", "--ob-th-border"},
		{`body .ob-grid.ob-th-border .slick-header-column`, "border-right-color", "--ob-th-border"},
	} {
		css.WriteString(rule.selector + "{" + rule.property + ":color(from var(" + rule.source + ") srgb " + channels + " / alpha)")
		if rule.source == "--ob-form-panel-background" {
			css.WriteString("!important") // Declared panel backgrounds are inline.
		}
		css.WriteString("}")
	}
	css.WriteString("}")
	return template.CSS(css.String()) //nolint:gosec // G203: static selectors and a numeric factor only.
}
