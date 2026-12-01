package report

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/metadata"
)

type reportSharedDateReader interface {
	ReadReportSharedMaxDate(context.Context, *metadata.InfoRegister) (*time.Time, error)
}

type sharedReportWorkbookKey struct{}

// WithSystemWorkbookContext identifies a server-side DSL export. Shared dates
// may be read in an actorless background workbook. User-specific context still
// requires a session.
func WithSystemWorkbookContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, sharedReportWorkbookKey{}, true)
}

func reportDateRegister(p Param, lookup access.EntityLookup) (*metadata.InfoRegister, error) {
	registers, ok := lookup.(interface {
		GetInfoRegister(string) *metadata.InfoRegister
	})
	if !ok || p.Type != "date" {
		return nil, fmt.Errorf("inforeg_max_date requires a date parameter and register metadata")
	}
	reg := registers.GetInfoRegister(strings.TrimSpace(p.Context.InfoRegMaxDate))
	if _, allowed := reg.SharedReportDateDimension(); !allowed {
		return nil, fmt.Errorf("inforeg_max_date requires a register with shared_report_max_date")
	}
	return reg, nil
}
