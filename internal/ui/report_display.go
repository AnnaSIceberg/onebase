package ui

import (
	"context"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/report"
)

type resultDisplayKey struct{}
type disclosureKey struct{}

func displayDisclosure(rep *report.Report, role string, params map[string]any) []string {
	rule := rep.ResultDisplayDisclosure
	if rule == nil || rule.Role != role || role == "" || len(rule.Flags) == 0 {
		return nil
	}
	for _, key := range rule.Flags {
		if enabled, ok := params[key].(bool); !ok || !enabled {
			return nil
		}
	}
	for _, key := range rule.ExcludeIfSet {
		if v := params[key]; v != nil && v != "" {
			return nil
		}
	}
	return rule.Fields
}

func resultDisplayContext(ctx context.Context, rep *report.Report, procedure string, params map[string]any) context.Context {
	var disclose []string
	var fields []string
	u := auth.UserFromContext(ctx)
	if !rep.External && procedure != "" && procedure == rep.ResultProc && u != nil && u.Has("report", rep.Name, "run") {
		for role, names := range rep.ResultDisplayFields {
			if u.IsAdmin || u.HasAnyRole([]string{role}) {
				fields = append(fields, names...)
				if !u.IsAdmin && u.HasAnyRole([]string{role}) {
					if selected := displayDisclosure(rep, role, params); len(selected) > 0 {
						disclose = selected
					}
				}
			}
		}
	}
	// A nested report cannot inherit its caller's display policy.
	ctx = context.WithValue(ctx, disclosureKey{}, disclose)
	return context.WithValue(ctx, resultDisplayKey{}, fields)
}
