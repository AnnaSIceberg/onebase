package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/query"
	reportpkg "github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/report/compose"
	"github.com/ivantit66/onebase/internal/report/resultfilter"
)

func (h *handler) loadReportResultSettingsV2(r *http.Request, rep *reportpkg.Report) (*reportpkg.UserReportSettings, error) {
	user := auth.UserFromContext(r.Context())
	login := ""
	if user != nil {
		login = user.Login
	}
	qs := r.URL.Query()
	_, hasPreset := qs["__preset"]
	loaded, err := resultfilter.ResolveSettings(r.Context(), h.store, rep.Name, login, qs.Get("__settings"), qs.Get("__preset"), hasPreset)
	if err != nil {
		return nil, err
	}
	return loaded.Settings, nil
}

func (h *handler) reportResultFilterPlanV2(r *http.Request, res query.Result, settings *reportpkg.UserReportSettings, rep *reportpkg.Report, variant string) (*resultfilter.Plan, error) {
	fields := resultfilter.Schema(res, h.sourceMeta, resultfilter.ReportAllowed(auth.UserFromContext(r.Context()), rep.WithVariantRenderer(variant)))
	composition := rep.ActiveComposition(variant)
	fields = slices.DeleteFunc(fields, func(field resultfilter.Field) bool {
		return composition.InternalField(field.Name)
	})
	var filters []reportpkg.Filter
	if settings != nil {
		filters = settings.Filters
	}
	return resultfilter.New(fields, filters, resultfilter.RegistryEnums(h.reg))
}

// Presence matters: an explicit empty variant selects the main query, including
// when a default preset stores a different variant.
func reportResultVariantV2(r *http.Request, settings *reportpkg.UserReportSettings) string {
	for _, key := range []string{"variant", "__variant"} {
		if values, present := r.URL.Query()[key]; present {
			if len(values) > 0 {
				return values[0]
			}
			return ""
		}
	}
	if settings != nil {
		return settings.Variant
	}
	return ""
}

func (h *handler) runReportResultFilteredV2(w http.ResponseWriter, r *http.Request, rep *reportpkg.Report, res *query.Result, mask access.QueryMaskPlan, variant string, plan *resultfilter.Plan, page, limit int) {
	composed := wantsReportComposition(r.URL.Query())
	offset, ok := reportPageOffset(page, limit)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid page", "", 0)
		return
	}
	opts := resultfilter.Options{MaxRows: limit, Offset: offset, CountAll: true}
	if composed {
		opts.MaxRows = restMaxLimit
		opts.Offset = 0
	}
	result, err := resultfilter.Run(r.Context(), h.store, res, plan, opts)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, resultfilter.ErrScanLimit) {
			status = http.StatusRequestEntityTooLarge
		}
		writeError(w, status, err.Error(), "", 0)
		return
	}
	if err := mask.Apply(result.Rows); err != nil {
		writeError(w, http.StatusForbidden, "masked field: "+err.Error(), "", 0)
		return
	}
	composition := rep.ActiveComposition(variant)
	if composed {
		if result.Truncated {
			writeError(w, http.StatusRequestEntityTooLarge, "filtered composition exceeds REST row budget", "", 0)
			return
		}
		if composition == nil {
			writeError(w, http.StatusBadRequest, "report has no composition", "", 0)
			return
		}
		kind, data, err := h.composeReportV2(result.Rows, composition)
		if err != nil {
			writeError(w, http.StatusBadRequest, "report composition error: "+err.Error(), "", 0)
			return
		}
		writeJSONV2(w, http.StatusOK, restV2Envelope{Data: data, Meta: &restV2Meta{Total: result.Total, Page: 1, Limit: result.Total, TotalPages: totalPages(result.Total, result.Total), Columns: reportPublicColumns(composition, result.Columns, nil), Composed: true, Variant: variant, Kind: kind}})
		return
	}
	columns := reportPublicColumns(composition, result.Columns, result.Rows)
	writeJSONV2(w, http.StatusOK, restV2Envelope{Data: result.Rows, Meta: &restV2Meta{Total: result.Total, Page: page, Limit: limit, TotalPages: totalPages(result.Total, limit), Columns: columns, Truncated: result.Truncated}})
}

func reportPublicColumns(comp *reportpkg.Composition, columns []string, rows []map[string]any) []string {
	if comp == nil || (len(comp.GroupingKeys) == 0 && len(comp.InternalFields) == 0) {
		return columns
	}

	for _, row := range rows {
		for key := range row {
			if reportInternalColumn(comp, key) {
				delete(row, key)
			}
		}
	}
	return slices.DeleteFunc(slices.Clone(columns), func(column string) bool {
		return reportInternalColumn(comp, column)
	})
}

func reportInternalColumn(comp *reportpkg.Composition, column string) bool {
	// Keep the legacy group-key and sort-column projection when keys
	// are active. Explicit internal fields also apply without keys.
	return (len(comp.GroupingKeys) > 0 && comp.IsGroupingKeyColumn(column)) ||
		slices.ContainsFunc(comp.InternalFields, func(name string) bool {
			return strings.EqualFold(name, column)
		})
}

func omitReportInternalDetails(comp *reportpkg.Composition, result *compose.Result) {
	if len(comp.GroupingKeys) == 0 && len(comp.InternalFields) == 0 {
		return
	}
	// The composer can retain auxiliary fields for sorting and styling.
	// Strip them only at the API boundary, after the calculation.
	omit := func(details []compose.DetailRow) {
		for _, detail := range details {
			for column := range detail.Values {
				if reportInternalColumn(comp, column) {
					delete(detail.Values, column)
				}
			}
			for column := range detail.Styles {
				if reportInternalColumn(comp, column) {
					delete(detail.Styles, column)
				}
			}
		}
	}
	var visit func([]*compose.Group)
	visit = func(groups []*compose.Group) {
		for _, group := range groups {
			omit(group.Details)
			visit(group.Children)
		}
	}
	omit(result.Details)
	visit(result.Groups)
}
