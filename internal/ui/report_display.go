package ui

import (
	"context"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/report"
)

type resultDisplayKey struct{}

func resultDisplayContext(ctx context.Context, rep *report.Report, procedure string) context.Context {
	var fields []string
	u := auth.UserFromContext(ctx)
	if !rep.External && procedure != "" && procedure == rep.ResultProc && u != nil && u.Has("report", rep.Name, "run") {
		for role, names := range rep.ResultDisplayFields {
			if u.IsAdmin || u.HasAnyRole([]string{role}) {
				fields = append(fields, names...)
			}
		}
	}
	// A nested report cannot inherit its caller's display policy.
	return context.WithValue(ctx, resultDisplayKey{}, fields)
}
