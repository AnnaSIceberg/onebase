package ui

// Рантайм-настройки отчёта (план 70): чтение пользовательских настроек из
// запроса и вычисление эффективной компоновки. Источник правок — панель
// «Настройки» на форме отчёта, которая пишет скрытое поле __settings (JSON
// report.UserReportSettings).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	reportpkg "github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/report/resultfilter"
	"github.com/ivantit66/onebase/internal/storage"
)

// maxUserSettingsBytes — потолок размера JSON пользовательских настроек отчёта
// (__settings), сохраняемого в _settings. Защищает от раздувания служебной
// таблицы произвольным вводом (issue #23). 64 КиБ с запасом покрывают любую
// разумную презентационную настройку (выбор/порядок колонок, отборы, сортировка).
const maxUserSettingsBytes = 64 * 1024

const standardReportPresetID = storage.StandardReportPresetID
const defaultReportPresetName = "Мой вариант"

// errSettingsTooLarge — отказ сохранить слишком большой блок __settings (issue #23).
var errSettingsTooLarge = errors.New("настройки отчёта слишком велики")

var errReportPresetNameRequired = errors.New("укажите название варианта отчёта")

type reportSettingsRequest struct {
	Err            error
	Settings       *reportpkg.UserReportSettings
	ActivePresetID string
}

// reportSettingsWithRequestVariant накладывает явный __variant из запроса поверх
// настроек отчёта. Это важно для селектора вариантов: обычный submit формы шлёт
// только __variant, без __settings, но выбранный вариант всё равно должен менять
// доверенную базовую компоновку.
func reportSettingsWithRequestVariant(r *http.Request, s *reportpkg.UserReportSettings) *reportpkg.UserReportSettings {
	variant, ok := requestFormValue(r, "__variant")
	if !ok {
		return s
	}
	if s == nil {
		s = &reportpkg.UserReportSettings{}
	} else {
		cp := *s
		if cp.Variant != variant {
			cp.ParamValues = nil
		}
		s = &cp
	}
	s.Variant = variant
	return s
}

func requestFormValue(r *http.Request, name string) (string, bool) {
	if err := r.ParseForm(); err != nil {
		return "", false
	}
	vs, ok := r.Form[name]
	if !ok {
		return "", false
	}
	if len(vs) == 0 {
		return "", true
	}
	return vs[0], true
}

func (s *Server) reportSettingsForRequest(r *http.Request, rep *reportpkg.Report) reportSettingsRequest {
	raw := r.FormValue("__settings")
	parsed, err := resultfilter.ParseSettings(raw)
	if err != nil {
		return reportSettingsRequest{Err: err}
	}
	if !reportSupportsRuntimeSettings(rep) {
		if parsed != nil && len(parsed.Filters) > 0 {
			return reportSettingsRequest{Settings: reportSettingsWithRequestVariant(r, parsed)}
		}
		return reportSettingsRequest{}
	}
	preset, hasPreset := requestFormValue(r, "__preset")
	if raw == "" && reportOpensAppliedSettings(r, preset, hasPreset) {
		if applied, ok := s.appliedReportSettings(r, rep, s.reportPresetSource(r, rep)); ok {
			return applied
		}
	}
	if raw == "" && reportPresetsByVariant(rep) {
		return s.variantReportSettings(r, rep, preset, hasPreset)
	}
	loaded, loadErr := resultfilter.ResolveSettings(r.Context(), s.store, rep.Name, currentUserLogin(r), raw, preset, hasPreset)
	if loadErr != nil {
		return reportSettingsRequest{Err: loadErr}
	}
	// Choosing a named preset submits the previous form's variant too. The
	// selected preset owns that variant; the standard preset and ordinary
	// variant selector still accept an explicitly empty main variant.
	if raw == "" && hasPreset && preset != "" && preset != standardReportPresetID {
		return reportSettingsRequest{Settings: loaded.Settings, ActivePresetID: loaded.PresetID}
	}
	return reportSettingsRequest{Settings: reportSettingsWithRequestVariant(r, loaded.Settings), ActivePresetID: loaded.PresetID}
}

// A subsystem link pins the source variant with the standard preset sentinel.
// It may restore the working settings of that variant. A user choosing the
// standard preset directly, including the reset redirect, still sees defaults.
func reportOpensAppliedSettings(r *http.Request, preset string, explicit bool) bool {
	if !explicit {
		return true
	}
	query := r.URL.Query()
	return r.Method == http.MethodGet && preset == standardReportPresetID &&
		query.Get("subsystem") != "" && query.Get("__variant") != ""
}

// The working state belongs to one source variant and never overwrites a named preset.
type appliedReportSettings struct {
	Settings json.RawMessage `json:"settings"`
	PresetID string          `json:"preset_id,omitempty"`
}

func appliedReportSettingsKey(rep *reportpkg.Report, variant string) string {
	return rep.Name + "/applied/" + variant
}

func (s *Server) appliedReportSettings(r *http.Request, rep *reportpkg.Report, variant string) (reportSettingsRequest, bool) {
	if s.store == nil || s.legacyEntityUI(r) {
		return reportSettingsRequest{}, false
	}
	raw, err := s.store.GetReportUserSettings(r.Context(), appliedReportSettingsKey(rep, variant), currentUserLogin(r))
	if err != nil || raw == "" {
		return reportSettingsRequest{Err: err}, err != nil
	}
	var applied appliedReportSettings
	if err := json.Unmarshal([]byte(raw), &applied); err != nil {
		return reportSettingsRequest{Err: err}, true
	}
	settings, err := resultfilter.ParseSettings(string(applied.Settings))
	if err != nil {
		return reportSettingsRequest{Err: err}, true
	}
	if settings == nil || settings.Variant != variant {
		return reportSettingsRequest{Err: fmt.Errorf("сохранённые настройки относятся к другому варианту отчёта")}, true
	}
	if applied.PresetID == standardReportPresetID && settings.Composition == nil &&
		len(settings.Filters) == 0 && len(settings.Sort) == 0 && len(settings.ParamValues) == 0 {
		return reportSettingsRequest{ActivePresetID: standardReportPresetID}, true
	}
	return reportSettingsRequest{Settings: settings, ActivePresetID: applied.PresetID}, true
}

func (s *Server) saveAppliedReportSettings(r *http.Request, rep *reportpkg.Report, variant, presetID, settings string) error {
	if settings == "" {
		var err error
		settings, err = (&reportpkg.UserReportSettings{Variant: variant}).JSON()
		if err != nil {
			return err
		}
	}
	raw, err := json.Marshal(appliedReportSettings{Settings: json.RawMessage(settings), PresetID: presetID})
	if err != nil {
		return err
	}
	return s.store.SaveReportUserSettings(r.Context(), appliedReportSettingsKey(rep, variant), currentUserLogin(r), string(raw))
}

func reportSupportsRuntimeSettings(rep *reportpkg.Report) bool {
	if rep == nil {
		return false
	}
	if rep.HasSavedParams() || strings.TrimSpace(rep.Query) != "" {
		return true
	}
	if rep.Composition != nil {
		return true
	}
	for i := range rep.Variants {
		if strings.TrimSpace(rep.Variants[i].Query) != "" {
			return true
		}
		if rep.Variants[i].Composition != nil {
			return true
		}
	}
	return false
}

func loadReportPresets(ctx context.Context, store *storage.DB, report, user string) []storage.ReportPreset {
	if store == nil {
		return nil
	}
	presets, err := store.ListReportPresets(ctx, report, user)
	if err != nil {
		return nil
	}
	out := presets[:0]
	for _, p := range presets {
		if p.ID == standardReportPresetID {
			continue
		}
		out = append(out, p)
	}
	return out
}

// Only opted-in reports that combine several source variants need distinct
// defaults. A qualified report key keeps their presets in the existing store.
func reportPresetsByVariant(rep *reportpkg.Report) bool {
	return rep.HasSavedParams() && len(rep.Variants) != 0
}

func reportPresetKey(rep *reportpkg.Report, variant string) string {
	if reportPresetsByVariant(rep) {
		return rep.Name + "/" + variant
	}
	return rep.Name
}

func (s *Server) reportPresetsForVariant(ctx context.Context, rep *reportpkg.Report, variant, user string) []storage.ReportPreset {
	presets := loadReportPresets(ctx, s.store, reportPresetKey(rep, variant), user)
	if !reportPresetsByVariant(rep) {
		return presets
	}
	// Older presets used the report key. Show them with the source variant
	// recorded in their settings until they are saved under that variant's key.
	hasDefault := slices.ContainsFunc(presets, func(p storage.ReportPreset) bool { return p.IsDefault })
	for _, legacy := range loadReportPresets(ctx, s.store, rep.Name, user) {
		st, err := reportpkg.ParseUserSettings(legacy.SettingsJSON)
		if err != nil || st == nil || st.Variant != variant {
			continue
		}
		legacy.IsDefault = legacy.IsDefault && !hasDefault
		presets = append(presets, legacy)
	}
	return presets
}

// Older links to a named preset contain only its ID. Its saved source
// variant continues to work for that owner even without __variant in the URL.
func (s *Server) reportPresetSource(r *http.Request, rep *reportpkg.Report) string {
	variant, explicit := requestFormValue(r, "__variant")
	if explicit || !reportPresetsByVariant(rep) || s.store == nil {
		return variant
	}
	id := r.FormValue("__preset")
	if id == "" || id == standardReportPresetID {
		return variant
	}
	ctx, user := r.Context(), currentUserLogin(r)
	if legacy, err := s.store.GetReportPreset(ctx, rep.Name, user, id); err == nil && legacy != nil {
		if settings, err := reportpkg.ParseUserSettings(legacy.SettingsJSON); err == nil && settings != nil {
			return settings.Variant
		}
	}
	for _, source := range rep.Variants {
		if p, err := s.store.GetReportPreset(ctx, reportPresetKey(rep, source.Name), user, id); err == nil && p != nil {
			return source.Name
		}
	}
	return variant
}

func (s *Server) variantReportSettings(r *http.Request, rep *reportpkg.Report, preset string, hasPreset bool) reportSettingsRequest {
	variant := s.reportPresetSource(r, rep)
	if hasPreset && (preset == "" || preset == standardReportPresetID) {
		return reportSettingsRequest{Settings: reportSettingsWithRequestVariant(r, nil), ActivePresetID: standardReportPresetID}
	}
	presets := s.reportPresetsForVariant(r.Context(), rep, variant, currentUserLogin(r))
	if selected := selectReportPreset(presets, preset, hasPreset); selected != nil {
		settings, err := resultfilter.ParseSettings(selected.SettingsJSON)
		return reportSettingsRequest{Settings: settings, ActivePresetID: selected.ID, Err: err}
	}
	if hasPreset {
		return reportSettingsRequest{Err: fmt.Errorf("вариант отчёта недоступен")}
	}
	key := reportPresetKey(rep, variant)
	if s.store != nil {
		raw, err := s.store.GetReportUserSettings(r.Context(), key, currentUserLogin(r))
		if err != nil {
			return reportSettingsRequest{Err: err}
		}
		settings, err := resultfilter.ParseSettings(raw)
		if err == nil && settings == nil {
			raw, err = s.store.GetReportUserSettings(r.Context(), rep.Name, currentUserLogin(r))
			if err == nil {
				settings, err = resultfilter.ParseSettings(raw)
			}
			if settings != nil && settings.Variant != variant {
				settings = nil
			}
		}
		return reportSettingsRequest{Settings: reportSettingsWithRequestVariant(r, settings), Err: err}
	}
	return reportSettingsRequest{Settings: reportSettingsWithRequestVariant(r, nil)}
}

func selectReportPreset(presets []storage.ReportPreset, id string, explicit bool) *storage.ReportPreset {
	if explicit {
		return activeReportPreset(presets, id)
	}
	if i := slices.IndexFunc(presets, func(p storage.ReportPreset) bool { return p.IsDefault }); i >= 0 {
		return &presets[i]
	}
	return nil
}

func activeReportPreset(presets []storage.ReportPreset, id string) *storage.ReportPreset {
	for i := range presets {
		if presets[i].ID == id {
			return &presets[i]
		}
	}
	return nil
}

// effectiveComposition вычисляет компоновку, по которой строится отчёт.
//
// БЕЗОПАСНОСТЬ (issue #1): база компоновки берётся ИСКЛЮЧИТЕЛЬНО из доверенной
// конфигурации (rep.ActiveComposition(variant)) — YAML отчёта. Пользовательские
// настройки (__settings, клиентский ввод) применяются ТОЛЬКО к презентационным
// аспектам через mergeUserComposition. Исполняемые выражения — Measures[].Expr и
// Conditional[].When — а также условное оформление (Conditional целиком) и
// навигация (DetailLink/DetailEntity, Chart) всегда остаются из доверенного
// блока. Без этого пользователь с правом report:run мог бы прислать произвольное
// DSL-выражение в Composition и исполнить его на сервере (файловые builtins,
// SSRF, при exec.enabled — запуск команд ОС).
func effectiveComposition(rep *reportpkg.Report, s *reportpkg.UserReportSettings) *reportpkg.Composition {
	variant := ""
	if s != nil {
		variant = s.Variant
	}
	base := rep.ActiveComposition(variant)
	if base == nil {
		return nil
	}
	comp := base
	if s != nil && s.Composition != nil {
		comp = mergeUserComposition(base, s.Composition)
	} else {
		// New mutable rule slices must be detached from the trusted registry.
		for _, measure := range base.Measures {
			if len(measure.Calculations) > 0 {
				cloned := *base
				cloned.Measures = cloneTrustedMeasures(base.Measures)
				comp = &cloned
				break
			}
		}
	}
	if s == nil || len(s.Sort) == 0 {
		return comp
	}
	out := *comp
	out.Sort = append([]reportpkg.SortKey(nil), s.Sort...)
	for i := range out.Sort {
		for _, level := range out.Levels() {
			for _, grouping := range level {
				if strings.EqualFold(out.Sort[i].Field, grouping) {
					out.Sort[i].Field = grouping
				}
			}
		}
		for _, measure := range out.Measures {
			if strings.EqualFold(out.Sort[i].Field, measure.Field) {
				out.Sort[i].Field = measure.Field
			}
		}
	}
	return &out
}

// reportSettingsPanelJSON возвращает JSON, которым панель «Настройка отчёта»
// инициализирует чекбоксы и скрытое поле __settings. Важно: это не индикатор
// пользовательской модификации. Если пользовательских настроек нет, но у отчёта
// есть базовая composition, панель всё равно должна показать её выбранной.
func reportSettingsPanelJSON(rep *reportpkg.Report, s *reportpkg.UserReportSettings) string {
	st := reportSettingsPanelState(rep, s)
	if st == nil {
		return ""
	}
	raw, err := st.JSON()
	if err != nil {
		return ""
	}
	return raw
}

func reportSettingsPanelState(rep *reportpkg.Report, s *reportpkg.UserReportSettings) *reportpkg.UserReportSettings {
	if !reportSupportsRuntimeSettings(rep) {
		return nil
	}
	// The panel stores a user order separately. Copying that effective order
	// into the legacy Composition field would resurrect it when all sort
	// rows are deleted and the Author variant's order should take over.
	baseSettings := s
	if s != nil && len(s.Sort) != 0 {
		copy := *s
		copy.Sort = nil
		baseSettings = &copy
	}
	comp := effectiveComposition(rep, baseSettings)
	out := &reportpkg.UserReportSettings{}
	if s != nil {
		out.Variant = s.Variant
		out.Filters = append([]reportpkg.Filter(nil), s.Filters...)
		out.Sort = append([]reportpkg.SortKey(nil), s.Sort...)
	}
	if comp != nil {
		out.Composition = panelComposition(comp)
	}
	if !rep.HasSavedParams() && strings.TrimSpace(rep.Query) == "" && out.Variant == "" && out.Composition == nil && len(out.Filters) == 0 && len(out.Sort) == 0 {
		return nil
	}
	return out
}

func panelComposition(c *reportpkg.Composition) *reportpkg.Composition {
	if c == nil {
		return nil
	}
	out := &reportpkg.Composition{
		Groupings:      append([]string(nil), c.Groupings...),
		GroupingLevels: c.GroupingLevels,
		MeasuresEdited: c.MeasuresEdited,
		Columns:        append([]string(nil), c.Columns...),
		Measures:       panelMeasures(c.Measures),
		Totals:         c.Totals,
		Detail:         c.Detail,
		Sort:           append([]reportpkg.SortKey(nil), c.Sort...),
		Appearance:     safeAppearance(c.Appearance),
	}
	return out
}

func panelMeasures(in []reportpkg.Measure) []reportpkg.Measure {
	if in == nil {
		return nil
	}
	out := make([]reportpkg.Measure, 0, len(in))
	for _, m := range in {
		// В панель уходит только презентация показателей. Expr не нужен для UI
		// и при обратной отправке всё равно берётся только из доверенной YAML-базы.
		out = append(out, reportpkg.Measure{
			Field:  m.Field,
			Agg:    m.Agg,
			Title:  m.Title,
			Align:  m.Align,
			Format: m.Format,
		})
	}
	return out
}

// mergeUserComposition строит итоговую компоновку на базе доверенной (base) и
// накладывает только БЕЗОПАСНЫЕ презентационные правки из пользовательской (u):
//
//   - набор/порядок группировок и колонок (Groupings, Columns) — данные, не код;
//   - набор/порядок и презентация показателей (Measures): для каждого показателя
//     пользователя берём презентационные поля (Agg/Title/Align/Format), но Expr
//     ВСЕГДА из доверенного показателя с тем же Field; показатель, которого нет
//     в доверенной компоновке, добавляется БЕЗ Expr (Expr обнуляется), чтобы
//     инъекция вычисляемого показателя не исполнялась;
//   - сортировка (Sort), итоги (Totals), детальные строки (Detail);
//   - общее оформление вывода (Appearance: линии сетки, зебра) — чистая
//     презентация без исполняемых выражений, поэтому берётся из пользовательского
//     ввода; Lines канонизируется safeAppearance (мусор → "").
//
// Из доверенной компоновки целиком наследуются ИСПОЛНЯЕМЫЕ и навигационные
// аспекты: Conditional (When+Style — When исполняется!), Chart, DetailLink,
// DetailEntity. Они НИКОГДА не берутся из пользовательского ввода.
func mergeUserComposition(base, u *reportpkg.Composition) *reportpkg.Composition {
	if base == nil {
		// Нет доверенной базы (отчёт без composition) — пользовательский ввод не
		// должен переводить плоский отчёт в режим СКД.
		return nil
	}
	// Доверенные показатели индексируются по полю, а повторяющиеся поля
	// однозначно связываются также по агрегату. Scope/Expr берутся только отсюда; презентационные поля служат
	// дефолтами, если пользовательский JSON пришёл частичным.
	trustedMeasures := make(map[string][]reportpkg.Measure, len(base.Measures))
	canonicalField := make(map[string]string)
	addCanonical := func(field string) {
		if field != "" {
			canonicalField[strings.ToLower(field)] = field
		}
	}
	for _, g := range base.Groupings {
		addCanonical(g)
	}
	for _, c := range base.Columns {
		addCanonical(c)
	}
	for _, m := range base.Measures {
		key := strings.ToLower(m.Field)
		trustedMeasures[key] = append(trustedMeasures[key], m)
		addCanonical(m.Field)
	}
	for _, sk := range base.Sort {
		addCanonical(sk.Field)
	}

	out := *base // копия: Conditional/Chart/DetailLink/DetailEntity — из доверенной.
	out.Measures = cloneTrustedMeasures(base.Measures)

	// Презентационные коллекции берём из пользовательского ввода, но только если
	// поле реально присутствовало. Старый UI отправлял частичный JSON и тем самым
	// случайно очищал Columns/Sort/Totals/Detail базовой СКД. Пустой набор
	// группировок или показателей для отчёта, где YAML задаёт их явно, считаем
	// повреждённой настройкой и не даём ей стереть стандартную компоновку.
	groupings := slices.DeleteFunc(canonicalStrings(u.Groupings, canonicalField), base.IsGroupingKeyColumn)
	invalidEmptyGroupings := len(base.Groupings) > 0 && u.Groupings != nil && len(groupings) == 0
	invalidEmptyMeasures := len(base.Measures) > 0 && u.Measures != nil && len(u.Measures) == 0 && !u.MeasuresEdited
	invalidEmptyComposition := invalidEmptyGroupings || invalidEmptyMeasures
	if !invalidEmptyComposition {
		if levels := userGroupingLevels(u.GroupingLevels, canonicalField); len(levels) > 0 {
			for _, level := range levels {
				for _, field := range level {
					if base.IsGroupingKeyColumn(field) || base.InternalField(field) {
						levels = nil
					}
				}
			}
			out.GroupingLevels = levels
		} else if u.Groupings != nil {
			out.Groupings = groupings
		}
	}
	if u.Columns != nil && !invalidEmptyComposition {
		columns := slices.DeleteFunc(canonicalStrings(u.Columns, canonicalField), base.IsGroupingKeyColumn)
		if len(u.Columns) == 0 || len(columns) > 0 {
			out.Columns = columns
		}
	}
	if u.Sort != nil {
		sort := canonicalSortKeys(u.Sort, canonicalField)
		out.Sort = slices.DeleteFunc(sort, func(key reportpkg.SortKey) bool {
			return base.IsGroupingKeyColumn(key.Field)
		})
	}
	// Totals/Detail пока не редактируются в runtime-панели, поэтому пустое
	// значение не должно стирать доверенную базу. Ненулевое значение применяем
	// для обратной совместимости с уже существующим JSON настроек.
	if u.Totals.Grand || u.Totals.Subtotals {
		out.Totals = u.Totals
	}
	if u.Detail {
		out.Detail = true
	}
	out.Appearance = safeAppearance(u.Appearance) // презентация: безопасно из пользователя

	// Показатели: презентация — из пользовательского ввода, Expr — только из
	// доверенной компоновки по однозначной identity, иначе сохраняем trusted набор.
	if (len(u.Measures) > 0 || (u.MeasuresEdited && u.Measures != nil)) && !invalidEmptyComposition {
		measures := make([]reportpkg.Measure, 0, len(u.Measures))
		unambiguous := true
		for _, m := range u.Measures {
			candidates := trustedMeasures[strings.ToLower(m.Field)]
			baseMeasure, ok := trustedPresetMeasure(candidates, m)
			if !ok {
				unambiguous = false
				break
			}
			agg := firstNonEmpty(m.Agg, baseMeasure.Agg)
			if len(candidates) > 1 || len(baseMeasure.Calculations) > 0 {
				agg = baseMeasure.Agg
			}
			field := m.Field
			if baseMeasure.Field != "" {
				field = baseMeasure.Field
			}
			safe := reportpkg.Measure{
				Field:  field,
				Agg:    agg,
				Title:  firstNonEmpty(m.Title, baseMeasure.Title),
				Align:  firstNonEmpty(m.Align, baseMeasure.Align),
				Format: firstNonEmpty(m.Format, baseMeasure.Format),
				// Expr НЕ из пользовательского ввода: берём доверенное значение
				// по имени поля; если показателя нет в доверенной — Expr пуст.
				Expr:          baseMeasure.Expr,
				Scope:         append([]string(nil), baseMeasure.Scope...),
				NullWhenEmpty: baseMeasure.NullWhenEmpty,
				Calculations:  append([]reportpkg.MeasureCalculation(nil), baseMeasure.Calculations...),
			}
			measures = append(measures, safe)
		}
		// A preset without a unique resource identity cannot rewrite the
		// trusted list. In particular Field+Agg duplicates never pick the last
		// Scope/Expr by accident, even when the client selects only one entry.
		if unambiguous {
			out.Measures = measures
			out.MeasuresEdited = u.MeasuresEdited
		}
	}
	return &out
}

// userGroupingLevels accepts presentation field names from the report editor.
func userGroupingLevels(in [][]string, canonical map[string]string) [][]string {
	const maxFields = 32
	if len(in) > maxFields {
		return nil
	}
	var out [][]string
	count := 0
	for _, level := range in {
		if len(level) == 0 || count+len(level) > maxFields {
			return nil
		}
		count += len(level)
		fields := make([]string, 0, len(level))
		for _, name := range canonicalStrings(level, canonical) {
			name = strings.TrimSpace(name)
			if name == "" || containsFold(fields, name) {
				return nil
			}
			fields = append(fields, name)
		}
		out = append(out, fields)
	}
	return out
}

func canonicalStrings(in []string, canonical map[string]string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, v := range in {
		if c := canonical[strings.ToLower(v)]; c != "" {
			out = append(out, c)
			continue
		}
		out = append(out, v)
	}
	return out
}

func canonicalSortKeys(in []reportpkg.SortKey, canonical map[string]string) []reportpkg.SortKey {
	if in == nil {
		return nil
	}
	out := make([]reportpkg.SortKey, 0, len(in))
	for _, sk := range in {
		if c := canonical[strings.ToLower(sk.Field)]; c != "" {
			sk.Field = c
		}
		out = append(out, sk)
	}
	return out
}

func firstNonEmpty(v, fallback string) string {
	if v != "" {
		return v
	}
	return fallback
}

func containsFold(values []string, want string) bool {
	for _, v := range values {
		if strings.EqualFold(v, want) {
			return true
		}
	}
	return false
}

// safeAppearance канонизирует оформление из пользовательского ввода (__settings —
// JSON, минует compform.normLines): Lines сводится к известным значениям, иначе
// "" (полная сетка). Рендер (appearanceClass) и так игнорирует неизвестный
// Lines, но канонизация не даёт мусору оседать в _settings. Zebra — bool, как есть.
func safeAppearance(a reportpkg.Appearance) reportpkg.Appearance {
	switch a.Lines {
	case "horizontal", "vertical", "both", "none": // допустимые
	default:
		a.Lines = ""
	}
	// CollapseTo — уровень начальной развёртки групп (issue #575). Значение
	// уходит числом в data-атрибут таблицы; отрицательное трактуем как 0
	// («свернуть всё»), чтобы в _settings не оседала бессмыслица.
	if a.CollapseTo != nil && *a.CollapseTo < 0 {
		zero := 0
		a.CollapseTo = &zero
	}
	return a
}

// loadUserSettings загружает сохранённые рантайм-настройки отчёта пользователя
// из _settings. Нет настроек или повреждённый JSON → nil (стандартный вид).
func loadUserSettings(ctx context.Context, store *storage.DB, report, user string) *reportpkg.UserReportSettings {
	raw, err := store.GetReportUserSettings(ctx, report, user)
	if err != nil || raw == "" {
		return nil
	}
	st, err := resultfilter.ParseSettings(raw)
	if err != nil {
		return nil
	}
	return st
}

// currentUserLogin возвращает логин текущего пользователя или "" для анонимной/
// однопользовательской сессии (настройки хранятся под пустым пользователем).
func currentUserLogin(r *http.Request) string {
	if u := auth.UserFromContext(r.Context()); u != nil {
		return u.Login
	}
	return ""
}

// reportFormURL — путь формы отчёта для редиректа после save/reset.
func reportFormURL(name string) string {
	return "/ui/report/" + url.PathEscape(strings.ToLower(name))
}

func reportFormURLWithPreset(name, presetID string) string {
	u := reportFormURL(name)
	if presetID == "" {
		return u
	}
	return u + "?__preset=" + url.QueryEscape(presetID)
}

func reportRunURLAfterSettingsSave(name string, params []reportpkg.Param, r *http.Request, presetID string) string {
	u, err := url.Parse(reportFormURL(name))
	if err != nil {
		return reportFormURLWithPreset(name, presetID)
	}
	q := u.Query()
	q.Set("__run", "1")
	if variant, present := requestFormValue(r, "__variant"); present {
		q.Set("__variant", variant)
	}
	if inlineTabularResult(r) {
		q.Set("__ob_inline_tabular", "1")
	}
	if presetID != "" {
		q.Set("__preset", presetID)
	}
	// Ссылка редиректа — снимок формы, как и ссылка выгрузки: параметр, который
	// на форме БЫЛ, уезжает в неё даже пустым. Пропустить пустой нельзя —
	// «ключа в ссылке нет» означает «пользователь не задавал», и после редиректа
	// reportParamValuesFromRequest подставил бы туда умолчание: очищенное поле и
	// снятая галка возвращались бы сразу после сохранения настроек.
	for _, p := range params {
		if p.Context != nil {
			continue
		}
		if val, ok := reportParamRequestValue(r, p); ok {
			q.Set(p.Name, val)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// reportParamsToSave takes the editable values from the same form that builds
// the report. Values in the incoming settings JSON cannot select saved inputs.
func (s *Server) reportParamsToSave(ctx context.Context, r *http.Request, rep *reportpkg.Report) (map[string]string, error) {
	out := make(map[string]string)
	for _, p := range rep.Params {
		if !p.SaveInPreset || rep.External {
			continue
		}
		value, present := reportParamRequestValue(r, p)
		if !present {
			continue
		}
		if value != "" && !s.canUseSavedReportRef(ctx, rep, p, value) {
			return nil, fmt.Errorf("недоступное значение параметра %s", p.Name)
		}
		out[p.Name] = value
	}
	return out, nil
}

func (s *Server) canUseSavedReportRef(ctx context.Context, rep *reportpkg.Report, p reportpkg.Param, value string) bool {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil {
		return false
	}
	target := s.reg.GetEntity(strings.TrimPrefix(p.Type, "reference:"))
	if target == nil {
		return false
	}
	scope := s.reportChoiceSourceContext(ctx, rep, p, target)
	allowed, err := s.reportChoiceSelectedAllowedWithParams(scope, target, id, storage.ListParams{})
	return err == nil && allowed
}

func reportPresetNameOrDefault(ctx context.Context, store *storage.DB, report, user, name string) string {
	name = strings.TrimSpace(name)
	if name != "" {
		return name
	}
	if store == nil {
		return defaultReportPresetName
	}
	presets, err := store.ListReportPresets(ctx, report, user)
	if err != nil {
		return defaultReportPresetName
	}
	used := make(map[string]struct{}, len(presets))
	for _, p := range presets {
		if p.ID == standardReportPresetID {
			continue
		}
		if n := strings.TrimSpace(p.Name); n != "" {
			used[strings.ToLower(n)] = struct{}{}
		}
	}
	if _, ok := used[strings.ToLower(defaultReportPresetName)]; !ok {
		return defaultReportPresetName
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s %d", defaultReportPresetName, i)
		if _, ok := used[strings.ToLower(candidate)]; !ok {
			return candidate
		}
	}
}

// reportSettingsSave сохраняет рантайм-настройки текущего пользователя (POST
// поля __settings) и возвращает на форму отчёта.
func (s *Server) reportSettingsSave(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, defaultFormMemoryBytes)
	rep := s.getReport(w, r)
	if rep == nil {
		return
	}
	if !s.requirePerm(w, r, "report", rep.Name, "run") {
		return
	}
	action := r.FormValue("__preset_action")
	raw := r.FormValue("__settings")
	// Лимит размера: не пускаем в _settings произвольно большой ввод (issue #23).
	if len(raw) > maxUserSettingsBytes {
		http.Error(w, s.errText(r, errSettingsTooLarge), http.StatusRequestEntityTooLarge)
		return
	}
	// Валидируем JSON и сохраняем реканонизированный вид (issue #23): битый JSON
	// отвергаем, а каноничная сериализация отбрасывает мусорные/лишние поля.
	st, err := reportpkg.ParseUserSettings(raw)
	if err != nil {
		http.Error(w, s.errText(r, err), http.StatusBadRequest)
		return
	}
	st = reportSettingsWithRequestVariant(r, st)
	if err := s.validateReportResultSettings(r, rep, st); err != nil {
		http.Error(w, s.errText(r, err), http.StatusBadRequest)
		return
	}
	variant := ""
	if st != nil {
		variant = st.Variant
	}
	if (action == "apply" || reportPresetsByVariant(rep)) && variant != "" && !slices.ContainsFunc(rep.Variants, func(v reportpkg.ReportVariant) bool { return v.Name == variant }) {
		http.Error(w, "вариант отчёта недоступен", http.StatusBadRequest)
		return
	}
	presetKey := reportPresetKey(rep, variant)
	canon := ""
	if normalized := reportSettingsPanelState(rep, st); normalized != nil {
		if action == "apply" || action == "save" || action == "save_as" {
			ctx := reportMandatoryReadContext(r.Context(), rep)
			normalized.ParamValues, err = s.reportParamsToSave(ctx, r, rep)
			if err != nil {
				http.Error(w, s.errText(r, err), http.StatusBadRequest)
				return
			}
		}
		if canon, err = normalized.JSON(); err != nil {
			http.Error(w, s.errText(r, err), http.StatusBadRequest)
			return
		}
	}
	if len(canon) > maxUserSettingsBytes {
		http.Error(w, s.errText(r, errSettingsTooLarge), http.StatusRequestEntityTooLarge)
		return
	}

	if action == "apply" {
		if s.legacyEntityUI(r) || !reportSupportsRuntimeSettings(rep) {
			http.Error(w, "настройки отчёта недоступны", http.StatusBadRequest)
			return
		}
		if rep.WithVariantRenderer(variant).ResultProc != "" && st != nil && len(st.Filters) > 0 {
			http.Error(w, s.errText(r, errReportFilterProducerUnproven), http.StatusUnprocessableEntity)
			return
		}
		presetID := r.FormValue("__preset")
		if activeReportPreset(s.reportPresetsForVariant(r.Context(), rep, variant, currentUserLogin(r)), presetID) == nil {
			presetID = standardReportPresetID
		}
		if err := s.saveAppliedReportSettings(r, rep, variant, presetID, canon); err != nil {
			s.serverError(w, r, err)
			return
		}
		http.Redirect(w, r, reportRunURLAfterSettingsSave(rep.Name, rep.Params, r, ""), http.StatusSeeOther)
		return
	}

	// Обратная совместимость: старые формы без __preset_action по-прежнему
	// сохраняют единственную настройку в _settings.
	if action == "" {
		if err := s.store.SaveReportUserSettings(r.Context(), presetKey, currentUserLogin(r), canon); err != nil {
			s.serverError(w, r, err)
			return
		}
		http.Redirect(w, r, reportRunURLAfterSettingsSave(rep.Name, rep.Params, r, ""), http.StatusSeeOther)
		return
	}

	user := currentUserLogin(r)
	presetID := r.FormValue("__preset")
	name := strings.TrimSpace(r.FormValue("__preset_name"))
	isDefault := r.FormValue("__preset_default") != ""

	if presetID == standardReportPresetID {
		presetID = ""
		_ = s.store.DeleteReportPreset(r.Context(), presetKey, user, standardReportPresetID)
	}
	sourceReport := presetKey
	if action == "save" && presetID != "" {
		presets := s.reportPresetsForVariant(r.Context(), rep, variant, user)
		if p := activeReportPreset(presets, presetID); p != nil {
			if name == "" {
				name = p.Name
			}
			sourceReport = p.Report
		} else {
			presetID = ""
		}
	}
	if action == "save_as" {
		presetID = ""
	}
	name = reportPresetNameOrDefault(r.Context(), s.store, presetKey, user, name)
	if name == "" {
		http.Error(w, s.errText(r, errReportPresetNameRequired), http.StatusBadRequest)
		return
	}
	id, err := s.store.SaveReportPresetFrom(r.Context(), storage.ReportPreset{
		ID:           presetID,
		Report:       presetKey,
		User:         user,
		Name:         name,
		SettingsJSON: canon,
		IsDefault:    isDefault,
	}, sourceReport)
	if err != nil {
		if errors.Is(err, storage.ErrReportPresetNameExists) {
			http.Error(w, s.errText(r, err), http.StatusConflict)
			return
		}
		http.Error(w, s.errText(r, err), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, reportRunURLAfterSettingsSave(rep.Name, rep.Params, r, id), http.StatusSeeOther)
}

func (s *Server) reportPresetDelete(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, defaultFormMemoryBytes)
	rep := s.getReport(w, r)
	if rep == nil {
		return
	}
	if !s.requirePerm(w, r, "report", rep.Name, "run") {
		return
	}
	presetID := r.FormValue("__preset")
	variant := r.FormValue("__variant")
	user := currentUserLogin(r)
	presets := s.reportPresetsForVariant(r.Context(), rep, variant, user)
	if p := activeReportPreset(presets, presetID); p != nil {
		if err := s.store.DeleteReportPreset(r.Context(), p.Report, user, presetID); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	if applied, ok := s.appliedReportSettings(r, rep, variant); ok && applied.ActivePresetID == presetID {
		if err := s.saveAppliedReportSettings(r, rep, variant, standardReportPresetID, ""); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	http.Redirect(w, r, reportStandardFormURL(rep, variant), http.StatusSeeOther)
}

// reportSettingsReset удаляет рантайм-настройки текущего пользователя — возврат
// к стандартному виду из конфигурации — и возвращает на форму отчёта.
func (s *Server) reportSettingsReset(w http.ResponseWriter, r *http.Request) {
	rep := s.getReport(w, r)
	if rep == nil {
		return
	}
	if !s.requirePerm(w, r, "report", rep.Name, "run") {
		return
	}
	variant := r.FormValue("__variant")
	if err := s.store.DeleteReportUserSettings(r.Context(), reportPresetKey(rep, variant), currentUserLogin(r)); err != nil {
		s.serverError(w, r, err)
		return
	}
	if !s.legacyEntityUI(r) {
		if err := s.saveAppliedReportSettings(r, rep, variant, standardReportPresetID, ""); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	http.Redirect(w, r, reportStandardFormURL(rep, variant), http.StatusSeeOther)
}

func reportStandardFormURL(rep *reportpkg.Report, variant string) string {
	path := reportFormURLWithPreset(rep.Name, standardReportPresetID)
	if variant != "" || reportPresetsByVariant(rep) {
		path += "&__variant=" + url.QueryEscape(variant)
	}
	return path
}

func trustedPresetMeasure(candidates []reportpkg.Measure, requested reportpkg.Measure) (reportpkg.Measure, bool) {
	if len(candidates) == 0 {
		return reportpkg.Measure{}, true
	}
	if len(candidates) == 1 {
		return candidates[0], true
	}
	aggKey := func(agg string) string {
		if agg == "" {
			return "sum"
		}
		return strings.ToLower(strings.TrimSpace(agg))
	}
	var found reportpkg.Measure
	count := 0
	for _, candidate := range candidates {
		if aggKey(candidate.Agg) == aggKey(requested.Agg) {
			found = candidate
			count++
		}
	}
	return found, count == 1
}
func cloneTrustedMeasures(in []reportpkg.Measure) []reportpkg.Measure {
	if in == nil {
		return nil
	}
	out := append([]reportpkg.Measure(nil), in...)
	for i := range out {
		if in[i].Calculations != nil {
			out[i].Calculations = append([]reportpkg.MeasureCalculation{}, in[i].Calculations...)
		}
		if in[i].Scope != nil {
			out[i].Scope = append([]string{}, in[i].Scope...)
		}
	}
	return out
}
