package ui

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
	reportpkg "github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/report/resultfilter"
)

func (s *Server) reportResultFilterFields(ctx context.Context, res query.Result, rep *reportpkg.Report) []resultfilter.Field {
	fields := resultfilter.Schema(res, s.sourceMeta, resultfilter.ReportAllowed(auth.UserFromContext(ctx), rep))
	for i := range fields {
		field := &fields[i]
		if field.RefEntity != "" {
			if ent := s.reg.GetEntity(field.RefEntity); ent != nil {
				field.Hierarchical = ent.Hierarchical && ent.Kind == metadata.KindCatalog
			}
		}
		if fields[i].EnumName != "" {
			fields[i].Values = resultfilter.RegistryEnums(s.reg)(fields[i].EnumName)
		}
	}
	return fields
}
func (s *Server) reportResultFilterPlan(ctx context.Context, res query.Result, settings *reportpkg.UserReportSettings, rep *reportpkg.Report) (*resultfilter.Plan, error) {
	var filters []reportpkg.Filter
	if settings != nil {
		filters = settings.Filters
	}
	fields := s.reportResultFilterFields(ctx, res, rep)
	if rep != nil {
		composition := effectiveComposition(rep, settings)
		fields = slices.DeleteFunc(fields, func(field resultfilter.Field) bool {
			return composition.InternalField(field.Name)
		})
	}
	return resultfilter.New(fields, filters, resultfilter.RegistryEnums(s.reg), s.reportReferenceSelection(ctx))
}
func (s *Server) orderReportResult(ctx context.Context, res query.Result, settings *reportpkg.UserReportSettings, rep *reportpkg.Report) (query.Result, error) {
	if settings == nil || len(settings.Sort) == 0 {
		return res, nil
	}
	fields := s.reportResultFilterFields(ctx, res, rep)
	if rep != nil {
		composition := effectiveComposition(rep, settings)
		fields = slices.DeleteFunc(fields, func(field resultfilter.Field) bool {
			return composition.InternalField(field.Name)
		})
	}
	return resultfilter.OrderSource(res, fields, settings.Sort, s.store.IsSQLite())
}

func (s *Server) runReportResultRows(ctx context.Context, res *query.Result, settings *reportpkg.UserReportSettings, maxRows int, rep *reportpkg.Report) ([]map[string]any, []string, bool, error) {
	plan, err := s.reportResultFilterPlan(ctx, *res, settings, rep)
	if err != nil {
		return nil, nil, false, err
	}
	ordered, err := s.orderReportResult(ctx, *res, settings, rep)
	if err != nil {
		return nil, nil, false, err
	}
	return s.runReportResultPlan(ctx, &ordered, plan, maxRows, rep)
}

func (s *Server) runReportResultPlan(ctx context.Context, res *query.Result, plan *resultfilter.Plan, maxRows int, rep *reportpkg.Report) ([]map[string]any, []string, bool, error) {
	ctx, close, err := rep.BeginFixedQueryRead(ctx, s.store)
	if err != nil {
		return nil, nil, false, err
	}
	defer close()
	if plan.Empty() {
		return query.RunLimit(ctx, s.store, res, maxRows)
	}
	result, err := resultfilter.Run(ctx, s.store, res, plan, resultfilter.Options{MaxRows: maxRows})
	return result.Rows, result.Columns, result.Truncated, err
}

// addReportResultFilterData only publishes proven and currently permitted
// descriptors. Error responses must not echo obsolete protected preset values.
func (s *Server) addReportResultFilterData(r *http.Request, data map[string]any) {
	rep, ok := data["Report"].(*reportpkg.Report)
	if !ok || rep == nil {
		return
	}
	settings, _ := data["UserSettings"].(*reportpkg.UserReportSettings)
	variant, _ := data["ActiveVariant"].(string)
	if settings != nil {
		variant = settings.Variant
	} else {
		settings = &reportpkg.UserReportSettings{Variant: variant}
	}
	values, _ := data["ParamValues"].(map[string]any)
	values, err := reportpkg.ResolveContextParams(r.Context(), rep, values, s.reg, s.store)
	if err != nil {
		return
	}
	text, _, err := rep.QueryForVariant(variant, values)
	if err != nil || strings.TrimSpace(text) == "" {
		return
	}
	res, err := s.compileReportVariantQuery(r.Context(), rep, variant, values)
	if err != nil {
		return
	}
	rep = rep.WithVariantRenderer(variant)
	if rep.DeniedFixedQuerySource(auth.UserFromContext(r.Context()), res.Sources) != "" {
		return
	}
	comp := effectiveComposition(rep, settings)
	fields := s.reportResultFilterFields(r.Context(), res, rep)
	fields = slices.DeleteFunc(fields, func(field resultfilter.Field) bool {
		return comp.InternalField(field.Name)
	})
	data["ReportFilterFields"] = fields
	options := s.reportSortFields(fields, rep, comp, s.resolveLang(r))
	data["ReportSortFields"] = options
	labels := make(map[string]string, len(options))
	for _, option := range options {
		labels[strings.ToLower(option.Name)] = option.Label
	}
	filterLabels := make(map[string]string, len(fields))
	for _, field := range fields {
		key := strings.ToLower(field.Name)
		label := labels[key]
		if strings.EqualFold(label, field.SourceField) && strings.EqualFold(field.Name, field.SourceField) {
			label = splitCamel(field.SourceField)
		}
		filterLabels[key] = label
	}
	data["ReportFilterLabels"] = filterLabels
	if columns, ok := data["ReportCols"].([]string); ok && comp != nil && len(comp.InternalFields) > 0 {
		data["ReportCols"] = slices.DeleteFunc(slices.Clone(columns), comp.InternalField)
	} else if data["ReportCols"] == nil {
		columns := make([]string, len(fields))
		for i, field := range fields {
			columns[i] = field.Name
		}
		data["ReportCols"] = columns
	}
	data["ReportHasComposition"] = comp != nil
	if comp != nil && !s.legacyEntityUI(r) {
		mask := s.reportOutputMaskPlan(r.Context(), res)
		if mask.Denied == "" {
			columns, _ := data["ReportCols"].([]string)
			columns = slices.DeleteFunc(slices.Clone(columns), func(name string) bool {
				return comp.InternalField(name) || comp.IsGroupingKeyColumn(name)
			})
			data["ReportGroupingOptions"] = reportGroupingOptions(columns, labels, mask)
			data["ReportMeasureOptions"] = reportMeasureOptions(rep.ActiveComposition(settings.Variant), comp, fields, labels, mask)
		}
	}
	if data["ReportSettingsJSON"] == nil {
		data["ReportSettingsJSON"] = reportSettingsPanelJSON(rep, settings)
	}
}
func (s *Server) validateReportResultSettings(r *http.Request, rep *reportpkg.Report, settings *reportpkg.UserReportSettings) error {
	if settings == nil || (len(settings.Filters) == 0 && len(settings.Sort) == 0) {
		return nil
	}
	values, err := reportParamValuesFromRequest(r, s.reportParamsForVariant(r.Context(), rep, settings.Variant), s.constantResolver(r.Context()))
	if err != nil {
		return err
	}
	values, err = reportpkg.ResolveContextParams(r.Context(), rep, values, s.reg, s.store)
	if err != nil {
		return err
	}
	res, err := s.compileReportVariantQuery(r.Context(), rep, settings.Variant, values, settings)
	if err != nil {
		return err
	}
	rep = rep.WithVariantRenderer(settings.Variant)
	if rep.DeniedFixedQuerySource(auth.UserFromContext(r.Context()), res.Sources) != "" {
		return errors.New("нет доступа к источнику отчёта")
	}
	if _, err := s.orderReportResult(r.Context(), res, settings, rep); err != nil {
		return err
	}
	_, err = s.reportResultFilterPlan(r.Context(), res, settings, rep)
	return err
}
