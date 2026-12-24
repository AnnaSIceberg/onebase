package ui

import (
	"context"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/query"
	reportpkg "github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/report/resultfilter"
)

func (s *Server) compileReportVariantQuery(ctx context.Context, rep *reportpkg.Report, variant string, params map[string]any, settings ...*reportpkg.UserReportSettings) (query.Result, error) {
	text, values, err := rep.QueryForVariant(variant, params)
	if err != nil {
		return query.Result{}, err
	}
	opts, err := s.queryCompileOptionsWithAccess(rep.ScopedQueryContext(ctx, variant, s.reg.MandatoryRowAccess()), text, values)
	if err != nil {
		return query.Result{}, err
	}
	opts.CompareRequestPhones = rep.AllowsRequestPhoneJoin()
	base, err := query.Compile(text, opts)
	if err != nil || len(settings) == 0 || settings[0] == nil || len(settings[0].Filters) == 0 {
		return base, err
	}
	fields := resultfilter.Schema(base, s.sourceMeta, resultfilter.ReportAllowed(auth.UserFromContext(ctx), rep.WithVariantRenderer(variant)))
	opts.ReportFilterPaths = resultfilter.KeyPaths(fields, settings[0].Filters)
	if len(opts.ReportFilterPaths) == 0 {
		return base, nil
	}
	return query.Compile(text, opts)
}
