package ui

import (
	"fmt"
	"html/template"
	"math"
	"strconv"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/csssafe"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/sheet"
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

// Keep the hue of configured tab labels, adjusting it against the active
// background, which has the lowest contrast in each palette.
func formTabTitleContrastColors(color string) string {
	rgb, err := strconv.ParseUint(sheet.ColorRGB(color), 16, 24)
	if err != nil {
		return ""
	}
	luminance := func(value uint64) float64 {
		linear := func(channel uint64) float64 {
			c := float64(channel&255) / 255
			if c <= 0.04045 {
				return c / 12.92
			}
			return math.Pow((c+0.055)/1.055, 2.4)
		}
		return 0.2126*linear(value>>16) + 0.7152*linear(value>>8) + 0.0722*linear(value)
	}
	shade := func(background, towards uint64) uint64 {
		bg := luminance(background)
		for step := uint64(0); step <= 20; step++ {
			blend := func(channel uint64) uint64 {
				return ((channel&255)*(20-step) + towards*step) / 20
			}
			candidate := blend(rgb>>16)<<16 | blend(rgb>>8)<<8 | blend(rgb)
			fg := luminance(candidate)
			if (math.Max(fg, bg)+0.05)/(math.Min(fg, bg)+0.05) >= 4.5 {
				return candidate
			}
		}
		return towards * 0x010101
	}
	return fmt.Sprintf("--ob-tab-label-light:#%06x;--ob-tab-label-dark:#%06x;", shade(0xd5e6fb, 0), shade(0x25466c, 255))
}
