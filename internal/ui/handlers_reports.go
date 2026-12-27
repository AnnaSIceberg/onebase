package ui

// HTTP-обработчики отчётов: форма параметров, запуск, экспорт в Excel.
// Выделено из handlers.go (план 55, этап 1) — перенос as-is.

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/ivantit66/onebase/internal/excel"
	"github.com/ivantit66/onebase/internal/metadata"
	reportpkg "github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/report/compose"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/scheduler"
	"github.com/ivantit66/onebase/internal/storage"
)

func (s *Server) reportForm(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, defaultFormMemoryBytes)
	rep := s.getReport(w, r)
	if rep == nil {
		return
	}
	if !s.requirePerm(w, r, "report", rep.Name, "run") {
		return
	}
	r = r.WithContext(reportMandatoryReadContext(r.Context(), rep))
	if r.URL.Query().Get("__run") == "1" {
		if err := r.ParseForm(); err != nil {
			http.Error(w, s.errText(r, err), 400)
			return
		}
		s.runReport(w, r, rep)
		return
	}
	user := currentUserLogin(r)
	supportsSettings := reportSupportsRuntimeSettings(rep)
	variant := s.reportPresetSource(r, rep)
	var presets []storage.ReportPreset
	if supportsSettings {
		presets = s.reportPresetsForVariant(r.Context(), rep, variant, user)
	}
	activePresetID, explicitPreset := requestFormValue(r, "__preset")
	if activePresetID == "" && !rep.HasSavedParams() {
		explicitPreset = false
	}
	activePreset := selectReportPreset(presets, activePresetID, explicitPreset)
	if activePreset != nil {
		activePresetID = activePreset.ID
	}
	// Если у отчёта нет ни параметров, ни вариантов компоновки, ни пользовательских
	// пресетов — строим сразу. Варианты/пресеты требуют формы с выбором.
	autoReport := len(rep.InputParams()) == 0 && len(rep.Variants) == 0 && len(presets) == 0
	if autoReport && ((supportsSettings && rep.FormActions == nil) || s.legacyEntityUI(r) || r.URL.Query().Get("__ob_report_form") != "1") {
		s.runReport(w, r, rep)
		return
	}
	// Умолчания видны сразу при открытии отчёта: поле «На дату» заполнено, и его
	// можно изменить до первого построения.
	var saved *reportpkg.UserReportSettings
	if activePreset != nil && rep.HasSavedParams() {
		saved, _ = reportpkg.ParseUserSettings(activePreset.SettingsJSON)
	}
	var appliedSettings *reportpkg.UserReportSettings
	if supportsSettings && reportOpensAppliedSettings(r, activePresetID, explicitPreset) {
		if applied, ok := s.appliedReportSettings(r, rep, variant); ok {
			if applied.Err != nil {
				http.Error(w, s.errText(r, applied.Err), http.StatusBadRequest)
				return
			}
			appliedSettings = applied.Settings
			saved = applied.Settings
			activePresetID = applied.ActivePresetID
			activePreset = activeReportPreset(presets, activePresetID)
		}
	}
	params := s.reportParamsWithSavedValues(r.Context(), rep, variant, saved)
	defaults, derr := reportParamDefaults(params, s.constantResolver(r.Context()))
	if derr != nil {
		s.serverError(w, r, derr)
		return
	}
	if err := reportpkg.ValidateEnumParams(rep.Params, defaults, s.reg); err != nil {
		s.serverError(w, r, err)
		return
	}
	page := map[string]any{
		"Report":           rep,
		"ReportAutoResult": autoReport,
		"ParamValues":      defaults,
		"ReportParams":     s.buildReportFormParams(r.Context(), r, rep, defaults, false),
		"ActiveVariant":    variant,
		"ReportPresets":    presets,
		"ActivePresetID":   activePresetID,
		"ActivePreset":     activePreset,
	}
	if appliedSettings != nil {
		if err := s.validateReportResultSettings(r, rep, appliedSettings); err != nil {
			page["QueryWarning"] = s.errText(r, err)
		} else {
			page["UserSettings"] = appliedSettings
		}
	}
	s.render(w, r, "page-report", page)
}

func (s *Server) reportRun(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, defaultFormMemoryBytes)
	rep := s.getReport(w, r)
	if rep == nil {
		return
	}
	if !s.requirePerm(w, r, "report", rep.Name, "run") {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, s.errText(r, err), 400)
		return
	}
	s.runReport(w, r, rep)
}

func (s *Server) reportParamsForVariant(ctx context.Context, rep *reportpkg.Report, variant string) []reportpkg.Param {
	return reportpkg.ResolveReportParamDefaults(ctx, rep, variant, s.store, s.reg)
}

func (s *Server) reportParamsWithSavedValues(ctx context.Context, rep *reportpkg.Report, variant string, settings *reportpkg.UserReportSettings) []reportpkg.Param {
	params := s.reportParamsForVariant(ctx, rep, variant)
	if !rep.HasSavedParams() || settings == nil || settings.Variant != variant || len(settings.ParamValues) == 0 {
		return params
	}
	params = slices.Clone(params)
	for i, p := range params {
		value, present := settings.ParamValues[p.Name]
		if p.SaveInPreset && present && (value == "" || s.canUseSavedReportRef(ctx, rep, p, value)) {
			params[i].Default = value
		}
	}
	return params
}

// constantResolver — источник значений констант для подстановки
// {{constant:Имя}} в умолчаниях параметров. Один на все пути отчёта, чтобы
// экран, экспорт и REST не разошлись в том, что считают значением настройки.
func (s *Server) constantResolver(ctx context.Context) scheduler.ConstantResolver {
	return scheduler.NewConstantResolver(ctx, s.store, s.reg)
}

// reportParamDefault возвращает значение параметра по умолчанию с раскрытыми
// подстановками ({{today}} и прочие) — той же грамматикой, что у виджетов и
// регламентных заданий. Пусто, если умолчание не задано.
func reportParamDefault(p reportpkg.Param, res scheduler.ConstantResolver) (string, error) {
	return scheduler.ResolveReportParamDefault(p, res)
}

// reportParamDefaults — значения параметров для ПЕРВОГО показа формы, пока
// пользователь ничего не выбирал. Без них поле с умолчанием стоит пустым до
// первого построения, и умолчание видно только в форме на странице результата —
// то есть ровно там, где оно уже не нужно.
func reportParamDefaults(params []reportpkg.Param, res scheduler.ConstantResolver) (map[string]any, error) {
	values := make(map[string]any, len(params))
	for _, p := range params {
		if p.Context != nil || p.DefaultOnRun {
			continue
		}
		val, err := reportParamDefault(p, res)
		if err != nil {
			return nil, err
		}
		if val == "" {
			continue
		}
		if p.Type == "bool" {
			// Строка "false" в шаблоне истинна — флажок встал бы вопреки
			// умолчанию, поэтому приводим к настоящему bool.
			values[p.Name] = parseParamValue(val, "bool")
			continue
		}
		values[p.Name] = val
	}
	return values, nil
}

// reportParamPresenceKey — имя скрытого поля-спутника флажка на форме
// параметров. См. reportParamRequestValue.
func reportParamPresenceKey(name string) string { return "__has." + name }

// reportParamRequestValue возвращает значение параметра из запроса и признак
// того, что параметр в запросе БЫЛ. Признак важнее значения: пустая строка от
// очищенного поля — это выбор пользователя, и умолчание её не перебивает;
// отсутствие ключа означает «не задавал», и только там подставляется умолчание.
//
// У флажка отсутствия ключа недостаточно: снятый checkbox браузер не отправляет
// вовсе, поэтому форма шлёт рядом с ним скрытый маркер `__has.<имя>`. Без
// маркера «снял галку» неотличимо от «не задавал», и умолчание true возвращало
// бы галку на место сразу после того, как её сняли.
func reportParamRequestValue(r *http.Request, p reportpkg.Param) (string, bool) {
	value := func(name string) (string, bool) {
		val, ok := requestFormValue(r, name)
		if ok && p.ChoiceMultiple {
			items, posted := r.PostForm[name]
			if !posted {
				items = r.Form[name]
			}
			val = strings.Join(items, ",")
		}
		return val, ok
	}
	if val, ok := value(p.Name); ok {
		return val, true
	}
	// DSL structures sent by ui.открытьФорму serialize their keys in lowercase.
	name := strings.ToLower(p.Name)
	if name != p.Name {
		if val, ok := value(name); ok {
			return val, true
		}
	}
	if _, ok := requestFormValue(r, reportParamPresenceKey(p.Name)); ok {
		return "", true
	}
	return "", false
}

func reportParamValuesFromRequest(r *http.Request, params []reportpkg.Param, res scheduler.ConstantResolver) (map[string]any, error) {
	paramValues := make(map[string]any, len(params))
	for _, p := range params {
		if p.Context != nil {
			continue
		}
		val, ok := reportParamRequestValue(r, p)
		if !ok {
			d, err := reportParamDefault(p, res)
			if err != nil {
				return nil, err
			}
			val = d
		}
		if val == "" {
			paramValues[p.Name] = nil
		} else {
			paramValues[p.Name] = val
		}
	}
	return paramValues, nil
}

func (s *Server) getReport(w http.ResponseWriter, r *http.Request) *reportpkg.Report {
	name := chi.URLParam(r, "name")
	if dec, err := url.PathUnescape(name); err == nil {
		name = dec
	}
	rep := s.reg.GetReport(name)
	if rep == nil {
		http.Error(w, "unknown report: "+name, 404)
		return nil
	}
	return rep
}

func inlineTabularResult(r *http.Request) bool {
	value, _ := requestFormValue(r, "__ob_inline_tabular")
	return value == "1"
}

func reportSettingsForTabularResult(rep *reportpkg.Report) bool {
	if len(rep.Variants) > 0 || rep.FormActions != nil {
		return true
	}
	for _, param := range rep.Params {
		if param.Context == nil {
			return true
		}
	}
	return false
}

func (s *Server) runReport(w http.ResponseWriter, r *http.Request, rep *reportpkg.Report) {
	r = r.WithContext(reportMandatoryReadContext(r.Context(), rep))
	opCtx, finish, ok := s.beginOperation(r, opReportRun, rep.Name)
	if !ok {
		http.Error(w, "слишком много одновременно выполняемых отчётов, повторите позже", http.StatusTooManyRequests)
		return
	}
	opCtx = access.WithReportOutput(opCtx)
	opStatus := "ok"
	opRows := 0
	opTruncated := false
	var opAttrs []slog.Attr
	defer func() { finish(opStatus, opRows, opTruncated, opAttrs...) }()
	// Выбранный вариант компоновки (параметр __variant); пусто → основной.
	variant := s.reportPresetSource(r, rep)
	user := currentUserLogin(r)
	var presets []storage.ReportPreset
	if reportSupportsRuntimeSettings(rep) {
		presets = s.reportPresetsForVariant(opCtx, rep, variant, user)
	}
	rs := s.reportSettingsForRequest(r, rep)
	if rs.Err != nil {
		opStatus = "error"
		http.Error(w, s.errText(r, rs.Err), http.StatusBadRequest)
		return
	}
	settings := rs.Settings
	resultVariant := variant
	if settings != nil {
		resultVariant = settings.Variant
	}
	if rep.WithVariantRenderer(resultVariant).ResultProc != "" {
		if raw, present := requestFormValue(r, "__settings"); present {
			explicit, err := reportpkg.ParseSourceSettings(raw)
			if err != nil {
				opStatus = "error"
				http.Error(w, s.errText(r, err), http.StatusBadRequest)
				return
			}
			if explicit != nil {
				settings = reportSettingsWithRequestVariant(r, explicit)
			}
		}
	}
	activePreset := activeReportPreset(presets, rs.ActivePresetID)
	if settings != nil {
		variant = settings.Variant
	}
	params := s.reportParamsWithSavedValues(opCtx, rep, variant, settings)
	paramValues, err := reportParamValuesFromRequest(r, params, s.constantResolver(opCtx))
	if err != nil {
		opStatus = "error"
		s.serverError(w, r, err)
		return
	}
	// Bind before every execution path, including result_proc in runtime.
	var contextErr error
	paramValues, contextErr = reportpkg.ResolveContextParams(opCtx, rep, paramValues, s.reg, s.store)
	if contextErr != nil {
		opStatus = "error"
		http.Error(w, reportpkg.ContextErrorText(contextErr), http.StatusForbidden)
		return
	}

	if err := reportpkg.ValidateEnumParams(rep.Params, paramValues, s.reg); err != nil {
		opStatus = "error"
		http.Error(w, s.errText(r, err), http.StatusBadRequest)
		return
	}

	if err := s.validateReportChoiceValues(opCtx, rep, paramValues); err != nil {
		opStatus = "error"
		http.Error(w, s.errText(r, err), http.StatusBadRequest)
		return
	}

	rep = rep.WithVariantRenderer(variant)
	comp := effectiveComposition(rep, settings)
	settingsJSON := reportSettingsPanelJSON(rep, settings)
	// Restore query parameter types after the form's text representation:
	// SQLite compares text and numbers differently; PostgreSQL needs type hints.
	// Keep paramValues unchanged so the form repopulates with the original strings.
	queryValues := make(map[string]any, len(paramValues))
	for k, v := range paramValues {
		queryValues[k] = v
	}
	for _, p := range rep.Params {
		if p.Context != nil {
			continue
		}
		// Числовые параметры констант сохраняют принятый тип и на экране:
		// строка меняет сравнение на SQLite и не сравнима с числом на PG.
		if p.Type == "number" {
			if str, ok := queryValues[p.Name].(string); ok {
				queryValues[p.Name] = parseParamValue(str, "number")
			}
			continue
		}
		str, _ := queryValues[p.Name].(string)
		v, perr := reportpkg.ParseParamValue(str, p, reportpkg.ParamParseForm)
		if perr != nil {
			// Экран прощает негодное значение: поле остаётся строкой, человек
			// правит его и строит снова. API на том же значении отвечает 400 —
			// расхождение намеренное, см. report.ParamParseMode.
			continue
		}
		queryValues[p.Name] = v
	}
	var writeAction *reportpkg.FormActionWrite
	if r.PostFormValue("__ob_report_write") == "1" {
		writeAction = s.reportWriteAction(opCtx, rep)
		if writeAction == nil || !reportpkg.ParamBoolValue(queryValues[writeAction.EnabledBy]) {
			opStatus = "error"
			http.Error(w, "Запись результата отчёта недоступна", http.StatusForbidden)
			return
		}
	}
	var tabularPage map[string]any
	if rep.ResultProc != "" && !s.legacyEntityUI(r) && inlineTabularResult(r) && reportSettingsForTabularResult(rep) {
		tabularPage = map[string]any{
			"Report":             rep,
			"ParamValues":        paramValues,
			"ReportParams":       s.buildReportParams(opCtx, s.resolveLang(r), rep.Params, paramValues, rep),
			"ActiveVariant":      variant,
			"UserSettings":       settings,
			"ReportSettingsJSON": settingsJSON,
			"ReportPresets":      presets,
			"ActivePresetID":     rs.ActivePresetID,
			"ActivePreset":       activePreset,
		}
	}
	var snapshot [32]byte
	if rep.ResultProc != "" {
		var err error
		opCtx, snapshot, err = s.captureReportScope(opCtx)
		if err != nil {
			opStatus = "error"
			s.writeTabularReportError(w, r, err)
			return
		}
		resultQuery, _, variantErr := rep.QueryForVariant(variant, queryValues)
		if variantErr == nil && strings.TrimSpace(resultQuery) == "" {
			if settings != nil && len(settings.Filters) > 0 {
				opStatus = "error"
				http.Error(w, "source filters cannot be applied to a queryless result_proc", http.StatusUnprocessableEntity)
				return
			}
			if err := s.runTabularReport(w, r.WithContext(opCtx), rep, queryValues, nil, snapshot, tabularPage); err != nil {
				opStatus = "error"
				s.writeTabularReportError(w, r, err)
			}
			return
		}
	}
	compiled, err := s.compileReportVariantQuery(opCtx, rep, variant, queryValues, settings)
	reportParams := s.buildReportFormParams(opCtx, r, rep, paramValues, true)
	if err != nil {
		opStatus = "error"
		s.render(w, r, "page-report", map[string]any{
			"Report":             rep,
			"QueryError":         err.Error(),
			"ParamValues":        paramValues,
			"ReportParams":       reportParams,
			"ActiveVariant":      variant,
			"UserSettings":       settings,
			"ReportSettingsJSON": settingsJSON,
			"ReportPresets":      presets,
			"ActivePresetID":     rs.ActivePresetID,
			"ActivePreset":       activePreset,
		})
		return
	}
	if denied := rep.DeniedOutputQuerySource(auth.UserFromContext(opCtx), compiled.Sources); denied != "" {
		opStatus = "error"
		s.renderForbidden(w, r)
		return
	}
	// Разбираем проекцию ДО выполнения SQL: простые колонки маскируются после
	// чтения, а поле под маской в отборе/группировке/агрегате отклоняет отчёт —
	// имена результирующих колонок могут быть заменены КАК/AS и сами по себе не
	// годятся как security provenance.
	filterPlan, err := s.reportResultFilterPlan(opCtx, compiled, settings, rep)
	if err != nil {
		opStatus = "error"
		http.Error(w, s.errText(r, err), http.StatusBadRequest)
		return
	}
	maskPlan := s.fixedReportOutputMaskPlan(opCtx, rep, compiled)
	if maskPlan.Denied != "" {
		opStatus = "error"
		s.render(w, r, "page-report", map[string]any{
			"Report":             rep,
			"QueryError":         s.tr(s.resolveLang(r), "Отчёт содержит защищённое поле и не может быть построен под текущей ролью") + ": " + maskPlan.Denied,
			"ParamValues":        paramValues,
			"ReportParams":       reportParams,
			"ActiveVariant":      variant,
			"UserSettings":       settings,
			"ReportSettingsJSON": settingsJSON,
			"ReportPresets":      presets,
			"ActivePresetID":     rs.ActivePresetID,
			"ActivePreset":       activePreset,
		})
		return
	}
	opAttrs = []slog.Attr{slog.String("sql_hash", sqlHash(compiled.SQL))}
	ordered, err := s.orderReportResult(opCtx, compiled, settings, rep)
	if err != nil {
		opStatus = "error"
		http.Error(w, s.errText(r, err), http.StatusBadRequest)
		return
	}
	rows, cols, truncated, err := s.runReportResultPlan(opCtx, &ordered, filterPlan, s.cfg.Limits.ReportMaxRows, rep)
	opTruncated = truncated
	opRows = len(rows)
	queryWarning := ""
	if truncated {
		queryWarning = s.tr(s.resolveLang(r), "Результат отчёта усечён лимитом строк. Уточните параметры или увеличьте report_max_rows.")
	}
	if err != nil {
		opStatus = operationStatus(opCtx, err)
		s.render(w, r, "page-report", map[string]any{
			"Report":             rep,
			"QueryError":         err.Error(),
			"ParamValues":        paramValues,
			"ReportParams":       reportParams,
			"ActiveVariant":      variant,
			"UserSettings":       settings,
			"ReportSettingsJSON": settingsJSON,
			"ReportPresets":      presets,
			"ActivePresetID":     rs.ActivePresetID,
			"ActivePreset":       activePreset,
		})
		return
	}
	// Маска ПДн — до компоновки, отборов и разрешения ссылок: группировки, итоги
	// и выгрузка строятся уже по замаскированным значениям (план 88E).
	if err := maskPlan.Apply(rows); err != nil {
		opStatus = "error"
		s.render(w, r, "page-report", map[string]any{
			"Report":             rep,
			"QueryError":         s.tr(s.resolveLang(r), "Отчёт содержит защищённое поле и не может быть построен под текущей ролью") + ": " + err.Error(),
			"ParamValues":        paramValues,
			"ReportParams":       reportParams,
			"ActiveVariant":      variant,
			"UserSettings":       settings,
			"ReportSettingsJSON": settingsJSON,
			"ReportPresets":      presets,
			"ActivePresetID":     rs.ActivePresetID,
			"ActivePreset":       activePreset,
		})
		return
	}
	if rep.ResultProc != "" {
		if truncated {
			// A module may derive totals, documents and drilldowns from its input.
			// Never publish a complete-looking snapshot built from cropped rows.
			opStatus = "limited"
			http.Error(w, s.tr(s.resolveLang(r), "Табличный документ не сформирован: входной запрос превысил report_max_rows. Уточните параметры отчёта."), http.StatusUnprocessableEntity)
			return
		}
		resultContext := s.withReportSourceFilters(opCtx, compiled, settings)
		if writeAction != nil {
			if _, err := s.executeReportResult(r.WithContext(resultContext), rep, writeAction.Procedure, queryValues, rows); err != nil {
				opStatus = "error"
				s.writeTabularReportError(w, r, err)
				return
			}
			if writeAction.StayOnReport {
				s.render(w, r, "page-report", map[string]any{
					"Report":             rep,
					"ParamValues":        paramValues,
					"ReportParams":       reportParams,
					"ActiveVariant":      variant,
					"UserSettings":       settings,
					"ReportSettingsJSON": settingsJSON,
					"ReportPresets":      presets,
					"ActivePresetID":     rs.ActivePresetID,
					"ActivePreset":       activePreset,
					"ReportWriteDone":    true,
				})
				return
			}
			target := "/ui/inforeg/" + url.PathEscape(strings.ToLower(writeAction.Register))
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		if err := s.runTabularReport(w, r.WithContext(resultContext), rep, queryValues, rows, snapshot, tabularPage); err != nil {
			opStatus = "error"
			s.writeTabularReportError(w, r, err)
		}
		return
	}
	rowCount := ""
	if !s.legacyEntityUI(r) {
		rowCount = s.resultRowCountLabel(r, len(rows))
	}
	detailLinkCol := ""
	if comp != nil {
		detailLinkCol = comp.DetailLink
	}
	drilldowns := &reportDrilldownRenderer{rep: rep, rowTitle: s.tr(s.resolveLang(r), "Действия"), doubleClick: !s.legacyEntityUI(r)}
	if len(rep.Drilldowns) > 0 {
		if err := reportpkg.ValidateDrilldowns(rep, s.reg); err != nil {
			opStatus = "error"
			http.Error(w, "invalid report drilldown metadata", http.StatusBadRequest)
			return
		}
	}
	comp = s.resolveReportViewReferences(opCtx, rows, compiled, comp, reportHasUserOrder(settings), append([]string{detailLinkCol}, reportDrilldownSourceFields(rep)...)...)

	// Typed source filters have already run before the accepted-row cap.

	if comp != nil {
		ev := newInterpEvaluator(s.interp)
		// Режим кросс-таблицы (pivot): измерения уходят в колонки. График в этом
		// режиме не строится (категории — это столбцы таблицы).
		if len(comp.Columns) > 0 {
			cr, cerr := compose.ComposeCross(rows, *comp, ev)
			if cerr != nil {
				opStatus = "error"
				s.render(w, r, "page-report", map[string]any{
					"Report": rep, "QueryError": cerr.Error(),
					"ParamValues": paramValues, "ReportParams": reportParams,
					"ActiveVariant":      variant,
					"UserSettings":       settings,
					"ReportSettingsJSON": settingsJSON,
					"ReportPresets":      presets,
					"ActivePresetID":     rs.ActivePresetID,
					"ActivePreset":       activePreset,
					"QueryWarning":       queryWarning,
				})
				return
			}
			s.render(w, r, "page-report", map[string]any{
				"Report":             rep,
				"ReportRowCount":     rowCount,
				"ComposedHTML":       renderCrossTablePresented(cr, comp, s.compositionPresentation(rep, comp, &compiled, s.resolveLang(r))),
				"Capped":             cr.Capped,
				"ComposeWarnings":    cr.Warnings,
				"ParamValues":        paramValues,
				"ReportParams":       reportParams,
				"ActiveVariant":      variant,
				"UserSettings":       settings,
				"ReportSettingsJSON": settingsJSON,
				"ReportPresets":      presets,
				"ActivePresetID":     rs.ActivePresetID,
				"ActivePreset":       activePreset,
				"ReportCols":         cols,
				"QueryWarning":       queryWarning,
			})
			return
		}
		res, cerr := compose.Compose(rows, *comp, ev)
		if cerr != nil {
			opStatus = "error"
			s.render(w, r, "page-report", map[string]any{
				"Report": rep, "QueryError": cerr.Error(),
				"ParamValues": paramValues, "ReportParams": reportParams,
				"ActiveVariant":      variant,
				"UserSettings":       settings,
				"ReportSettingsJSON": settingsJSON,
				"ReportPresets":      presets,
				"ActivePresetID":     rs.ActivePresetID,
				"ActivePreset":       activePreset,
				"QueryWarning":       queryWarning,
			})
			return
		}
		presentation := s.compositionPresentation(rep, comp, &compiled, s.resolveLang(r))
		var chartOption map[string]any
		if comp.Chart != nil {
			chartOption = buildComposedChart(res, comp.Chart, rows, *comp, ev, presentation)
		}
		s.render(w, r, "page-report", map[string]any{
			"Report":             rep,
			"ReportRowCount":     rowCount,
			"GeneratedHeading":   reportHeading(auth.UserFromContext(opCtx), comp, time.Now().In(presentation.location())),
			"ComposedHTML":       renderComposedTablePresented(res, comp, presentation, drilldowns),
			"Capped":             res.Capped,
			"ComposeWarnings":    res.Warnings,
			"ChartOption":        chartOption,
			"ParamValues":        paramValues,
			"ReportParams":       reportParams,
			"ActiveVariant":      variant,
			"UserSettings":       settings,
			"ReportSettingsJSON": settingsJSON,
			"ReportPresets":      presets,
			"ActivePresetID":     rs.ActivePresetID,
			"ActivePreset":       activePreset,
			"ReportCols":         cols,
			"QueryWarning":       queryWarning,
		})
		return
	}

	var chartOption map[string]any
	if rep.ChartProc != "" {
		chartOption = s.runChartProc(opCtx, rep, rows, paramValues)
	}

	s.render(w, r, "page-report", map[string]any{
		"Report":             rep,
		"Cols":               cols,
		"Rows":               rows,
		"Drilldowns":         drilldowns,
		"ReportRowCount":     rowCount,
		"ParamValues":        paramValues,
		"ChartOption":        chartOption,
		"ReportParams":       reportParams,
		"ActiveVariant":      variant,
		"UserSettings":       settings,
		"ReportSettingsJSON": settingsJSON,
		"ReportPresets":      presets,
		"ActivePresetID":     rs.ActivePresetID,
		"ActivePreset":       activePreset,
		"ReportCols":         cols,
		"QueryWarning":       queryWarning,
	})
}

func (s *Server) runChartProc(ctx context.Context, rep *reportpkg.Report, rows []map[string]any, paramValues map[string]any) map[string]any {
	procDecl := s.reg.GetProcedure(rep.Name, rep.ChartProc)
	if procDecl == nil {
		procDecl = s.reg.GetModuleProc(rep.ChartProc)
	}
	if procDecl == nil {
		return nil
	}

	mc := runtime.NewMovementsCollector("report", uuid.Nil)
	dslVars, txState := s.buildDSLVarsTx(ctx, mc)
	defer rollbackDSLExecution(txState)

	resultArray := &interpreter.Array{}
	for _, row := range rows {
		st := interpreter.NewStructFromMap(row)
		resultArray.CallMethod("добавить", []any{st})
	}
	dslVars["Результат"] = resultArray
	dslVars["Result"] = resultArray
	dslVars["Параметры"] = &interpreter.MapThis{M: paramValues}

	var result any
	runErr := s.interp.RunWithResult(procDecl, &interpreter.MapThis{M: paramValues}, &result, dslVars)
	if runErr = finishDSLExecution(txState, runErr); runErr != nil {
		return nil
	}

	chart, ok := result.(*interpreter.Chart)
	if !ok {
		return nil
	}
	return chart.ToEChartsOption()
}

// applyResolvedLabels подставляет наименования вместо UUID в строках отчёта,
// пропуская колонку skipCol. Колонка detail_link хранит UUID регистратора для
// ссылки на документ — его нельзя превращать в имя, иначе drill-down строит
// /ui/.../<имя> вместо /<uuid> и ломается (issue #87). Имя колонки сравнивается
// регистронезависимо: колонки запроса приходят в нижнем регистре, а detail_link
// в composition — в исходном.
func applyResolvedLabels(rows []map[string]any, uuidToLabel map[string]string, skipCols ...string) {
	for _, row := range rows {
		for col, v := range row {
			if reportColumnSkipped(col, skipCols) {
				// UUID остаётся для ссылки, а представление кладём рядом: то же
				// поле может быть и колонкой detail_fields, где нужен текст.
				if str, ok := v.(string); ok && len(skipCols) > 0 && strings.EqualFold(col, skipCols[0]) {
					if label, found := uuidToLabel[str]; found && label != "" {
						row[reportDetailLinkLabelKey] = label
					}
				}
				continue
			}
			if str, ok := v.(string); ok {
				if label, found := uuidToLabel[str]; found && label != "" {
					row[col] = label
				}
			}
		}
	}
}

// reportParamUI is a template-friendly wrapper around a report parameter.
type reportParamUI struct {
	FormHidden  bool
	FormFilter  bool
	VisibleWhen *reportpkg.ParamVisibility
	Hidden      bool
	Choice      reportpkg.Param
	Name        string
	Label       string
	Type        string // raw type string
	IsDate      bool
	// IsDateTime — тип datetime: поле принимает время суток, а не только дату.
	IsDateTime  bool
	IsNum       bool
	IsBool      bool
	IsSel       bool
	IsEnum      bool
	EnumOptions []EnumOption
	IsRef       bool
	Options     []string         // for IsSel
	Opts        []map[string]any // for IsRef: [{id, _label}]
	// ChoiceShowDeleted — ключ choice_show_deleted параметра.
	ChoiceShowDeleted *bool
	NativeChoice      bool
	DocumentChoice    bool
	// RefEntity — имя сущности (для IsRef), используется на UI для лупы
	// в picker'е (открытие карточки через /ui/_ref-open/<entity>/<id>).
	RefEntity string
	// Nonempty only for untouched dates with an override in a report variant.
	VariantDefaults   map[string]string
	ReferenceChoices  []reportParamUI
	SelectedReference string
}

// Only track date parameters whose defaults can change with the variant.
func (s *Server) buildReportFormParams(ctx context.Context, r *http.Request, rep *reportpkg.Report, values map[string]any, submitted bool) []reportParamUI {
	params := s.buildReportParams(ctx, s.resolveLang(r), s.reportParamsForVariant(ctx, rep, ""), values, rep)
	if len(rep.Variants) == 0 {
		return params
	}
	res := s.constantResolver(ctx)
	for i, ui := range params {
		param := ui.Choice
		enhancedDate := param.ShowDateOnly() && !s.legacyEntityUI(r)
		if !ui.IsDate && !ui.IsDateTime && !enhancedDate {
			continue
		}
		if submitted {
			if _, present := reportParamRequestValue(r, param); present {
				continue
			}
		}
		defaults := make(map[string]string)
		for _, variant := range rep.Variants {
			raw, overridden := variant.ParamDefaults[param.Name]
			if !overridden || raw == param.Default {
				continue
			}
			override := param
			override.Default = raw
			// An invalid inactive default is reported by the normal run handler if selected.
			value, _ := reportParamDefault(override, res)
			if enhancedDate {
				value = parseDateInputValue(value)
			}
			defaults[variant.Name] = value
		}
		if len(defaults) == 0 {
			continue
		}
		value, _ := reportParamDefault(param, res)
		if enhancedDate {
			value = parseDateInputValue(value)
		}
		defaults[""] = value
		params[i].VariantDefaults = defaults
	}
	return params
}

// buildReportParams builds UI-ready param descriptors with bounded reference options.
func (s *Server) buildReportParams(ctx context.Context, lang string, params []reportpkg.Param, values map[string]any, reports ...*reportpkg.Report) []reportParamUI {
	out := make([]reportParamUI, 0, len(params))
	choiceGroups := make(map[string]int)
	for _, p := range params {
		if p.Context != nil || p.DefaultOnRun {
			continue
		}
		if p.FormHidden {
			out = append(out, reportParamUI{Name: p.Name, FormHidden: true})
			continue
		}
		ui := reportParamUI{
			FormFilter:  p.FormFilter,
			VisibleWhen: p.VisibleWhen,
			Hidden:      !reportpkg.ParamVisible(params, p, values),
			Choice:      p,
			Name:        p.Name,
			Label:       p.DisplayLabel(lang),
			Type:        p.Type,
		}
		switch {
		case p.Type == "date":
			ui.IsDate = true
		case p.Type == "datetime":
			ui.IsDateTime = true
		case p.Type == "number":
			ui.IsNum = true
		case p.Type == "bool":
			ui.IsBool = true
		case p.Type == "select":
			ui.IsSel = true
			ui.Options = p.Options
		case strings.HasPrefix(p.Type, "enum:"):
			ui.IsEnum = true
			// Use the same ordered and localized choices as native enum fields.
			opts := s.loadEnumOptions(&metadata.Entity{Fields: []metadata.Field{{Name: p.Name, EnumName: strings.TrimPrefix(p.Type, "enum:")}}}, lang)
			ui.EnumOptions = opts[p.Name]
		case strings.HasPrefix(p.Type, "reference:"):
			ui.IsRef = true
			entityName := strings.TrimPrefix(p.Type, "reference:")
			ui.RefEntity = entityName
			ui.ChoiceShowDeleted = p.ChoiceShowDeleted
			ui.NativeChoice = s.reportUsesNativeChoice(ctx, entityName)
			if ui.NativeChoice {
				ui.ChoiceShowDeleted = nil
			}
			if entity := s.reg.GetEntity(entityName); entity != nil {
				ui.DocumentChoice = entity.Kind == metadata.KindDocument && p.FormReferenceChoice != ""
				rows, _ := s.reportInitialChoiceOptions(ctx, p, params, values, entity, reports...)
				ui.Opts = rows
			}
		}
		if label := p.FormReferenceChoice; label != "" {
			pos, found := choiceGroups[label]
			if !found {
				pos = len(out)
				choiceGroups[label] = pos
				out = append(out, reportParamUI{Label: label, SelectedReference: p.Name})
			}
			group := &out[pos]
			group.ReferenceChoices = append(group.ReferenceChoices, ui)
			if refValueString(values[p.Name]) != "" {
				group.SelectedReference = p.Name
			}
			continue
		}
		out = append(out, ui)
	}
	return out
}

type reportExportError struct {
	status int
	prefix string
	err    error
}

func (e *reportExportError) Error() string {
	return e.err.Error()
}

func newReportExportError(status int, prefix string, err error) error {
	return &reportExportError{status: status, prefix: prefix, err: err}
}

func (s *Server) writeReportExportError(w http.ResponseWriter, r *http.Request, err error) {
	if ee, ok := err.(*reportExportError); ok {
		http.Error(w, s.reportExportErrorText(r, err), ee.status)
		return
	}
	http.Error(w, "report export error: "+s.errText(r, err), http.StatusInternalServerError)
}

func reportHeading(user *auth.User, spec *reportpkg.Composition, at time.Time) string {
	if spec.GeneratedHeading == "" || user == nil {
		return ""
	}
	name := strings.TrimSpace(user.FullName)
	if name == "" {
		name = user.Login
	}
	return fmt.Sprintf("%s · Автор %s · Дата формирования %s", spec.GeneratedHeading, name, at.Format("02.01.2006 15:04:05"))
}

type reportExportStats struct {
	heading     string
	rows        int
	truncated   bool
	attrs       []slog.Attr
	rowStyles   []excel.RowStyle
	composition *reportpkg.Composition
	keepWords   bool
}

func (stats reportExportStats) excelPresentation(columns int) excel.ListPresentation {
	return excel.ListPresentation{
		Heading:         stats.heading,
		GroupNumbers:    true,
		ColumnAlignment: stats.measureAlignment(columns),
		WrapText:        stats.composition != nil || stats.keepWords,
		KeepWords:       stats.keepWords,
	}
}

func reportExportOpStatus(ctx context.Context, err error) string {
	if err == nil {
		return "ok"
	}
	if ee, ok := err.(*reportExportError); ok && ee.status == http.StatusRequestEntityTooLarge {
		return "limited"
	}
	return operationStatus(ctx, err)
}

// reportExportRows produces the flat, pivot or composed export after the
// shared export path resolves the effective settings and variant.
func (s *Server) reportExportRows(ctx context.Context, r *http.Request, rep *reportpkg.Report, settings *reportpkg.UserReportSettings, variant string, stats *reportExportStats) (headers []string, rows [][]any, err error) {
	if stats != nil {
		stats.rowStyles = nil
		stats.heading = ""
		stats.keepWords = !s.legacyEntityUI(r)
	}
	comp := effectiveComposition(rep, settings)
	if stats != nil {
		stats.composition = comp
	}
	paramValues, err := s.reportExportParamValues(ctx, r, rep, variant, settings)
	if err != nil {
		return nil, nil, err
	}
	compiled, err := s.compileReportVariantQuery(ctx, rep, variant, paramValues, settings)
	if err != nil {
		return nil, nil, newReportExportError(http.StatusBadRequest, "query compile error", err)
	}
	rep = rep.WithVariantRenderer(variant)
	if denied := rep.DeniedFixedQuerySource(auth.UserFromContext(ctx), compiled.Sources); denied != "" {
		return nil, nil, newReportExportError(http.StatusForbidden, "source access", fmt.Errorf("нет доступа к объекту: %s", denied))
	}
	filterPlan, err := s.reportResultFilterPlan(ctx, compiled, settings, rep)
	if err != nil {
		return nil, nil, newReportExportError(http.StatusBadRequest, "report filter", err)
	}
	maskPlan := s.fixedReportOutputMaskPlan(ctx, rep, compiled)
	if maskPlan.Denied != "" {
		return nil, nil, newReportExportError(http.StatusForbidden, "masked field", fmt.Errorf("отчёт содержит защищённое поле: %s", maskPlan.Denied))
	}
	if stats != nil {
		stats.attrs = []slog.Attr{slog.String("sql_hash", sqlHash(compiled.SQL))}
	}
	ordered, err := s.orderReportResult(ctx, compiled, settings, rep)
	if err != nil {
		return nil, nil, newReportExportError(http.StatusBadRequest, "report sort", err)
	}
	data, cols, truncated, err := s.runReportResultPlan(ctx, &ordered, filterPlan, s.cfg.Limits.ExportMaxRows, rep)
	if stats != nil {
		stats.rows = len(data)
		stats.truncated = truncated
	}
	if err != nil {
		return nil, nil, newReportExportError(http.StatusInternalServerError, "query error", err)
	}
	if truncated {
		return nil, nil, newReportExportError(http.StatusRequestEntityTooLarge, "export limit", fmt.Errorf("результат выгрузки превышает export_max_rows"))
	}
	// Маска ПДн до компоновки и выгрузки (план 88E): в файл уходит то же
	// значение, что видно в отчёте на экране.
	if err := maskPlan.Apply(data); err != nil {
		return nil, nil, newReportExportError(http.StatusForbidden, "masked field", err)
	}
	detailLinkCol := ""
	if comp != nil {
		detailLinkCol = comp.DetailLink
	}
	comp = s.resolveReportViewReferences(ctx, data, compiled, comp, reportHasUserOrder(settings), append([]string{detailLinkCol}, reportDrilldownSourceFields(rep)...)...)

	// The export consumes the same filtered source as the screen.

	// Если отчёт использует компоновщик — строим дерево групп/итогов.
	if comp != nil {
		ev := newInterpEvaluator(s.interp)
		// Кросс-таблица (pivot): измерения-колонки выгружаются в столбцы листа.
		if len(comp.Columns) > 0 {
			cr, cerr := compose.ComposeCross(data, *comp, ev)
			if cerr != nil {
				return nil, nil, newReportExportError(http.StatusInternalServerError, "compose error", cerr)
			}
			h, xr, styles := crossSheetRowsPresented(cr, comp, s.compositionPresentation(rep, comp, &compiled, s.resolveLang(r)))
			if stats != nil {
				stats.rowStyles = styles
			}
			return h, xr, nil
		}
		res, cerr := compose.Compose(data, *comp, ev)
		if cerr != nil {
			return nil, nil, newReportExportError(http.StatusInternalServerError, "compose error", cerr)
		}
		presentation := s.compositionPresentation(rep, comp, &compiled, s.resolveLang(r))
		h, xr, styles := composedRowsPresented(res, comp, presentation)
		if stats != nil {
			stats.heading = reportHeading(auth.UserFromContext(ctx), comp, time.Now().In(presentation.location()))
			stats.rowStyles = styles
		}
		return h, xr, nil
	}

	// Плоский путь (без компоновки) — обратная совместимость.
	flat := make([][]any, len(data))
	for i, row := range data {
		cells := make([]any, len(cols))
		for j, col := range cols {
			cells[j] = row[col]
		}
		flat[i] = cells
	}
	return cols, flat, nil
}

func (s *Server) reportExportParamValues(ctx context.Context, r *http.Request, rep *reportpkg.Report, variant string, settings *reportpkg.UserReportSettings) (map[string]any, error) {
	params := s.reportParamsWithSavedValues(ctx, rep, variant, settings)
	paramValues := make(map[string]any, len(params))
	// Ссылка выгрузки — снимок формы: reportParamQuery выкладывает в неё ВСЕ
	// объявленные параметры, включая пустые. Поэтому здесь работает то же
	// правило, что и на экране: умолчание подставляется, только если параметра в
	// ссылке нет вовсе (прямой вызов /export/excel без параметров).
	qs := r.URL.Query()
	for _, p := range params {
		if p.Context != nil {
			continue
		}
		val := qs.Get(p.Name)
		if p.ChoiceMultiple {
			val = strings.Join(qs[p.Name], ",")
		}
		if _, ok := qs[p.Name]; !ok {
			d, derr := reportParamDefault(p, s.constantResolver(ctx))
			if derr != nil {
				return nil, derr
			}
			val = d
		}
		if p.Type == "number" {
			paramValues[p.Name] = parseParamValue(val, "number")
			continue
		}
		v, perr := reportpkg.ParseParamValue(val, p, reportpkg.ParamParseForm)
		if perr != nil {
			v = val // как на экране: негодное значение остаётся строкой
		}
		paramValues[p.Name] = v
	}
	paramValues, err := reportpkg.ResolveContextParams(ctx, rep, paramValues, s.reg, s.store)
	if err != nil {
		return nil, newReportExportError(http.StatusForbidden, "report context", err)
	}
	if err := reportpkg.ValidateEnumParams(rep.Params, paramValues, s.reg); err != nil {
		return nil, newReportExportError(http.StatusBadRequest, "invalid report parameter", err)
	}
	if err := s.validateReportChoiceValues(ctx, rep, paramValues); err != nil {
		return nil, newReportExportError(http.StatusBadRequest, "report parameters", err)
	}
	return paramValues, nil
}

func (s *Server) reportExcel(w http.ResponseWriter, r *http.Request) {
	s.serveReportExport(w, r, "excel")
}
