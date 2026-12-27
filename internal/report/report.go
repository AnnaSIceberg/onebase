package report

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // IANA zones also work in packaged Windows builds.

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
)

type Param struct {
	Name    string            `yaml:"name"`
	Type    string            `yaml:"type"`    // string, date, datetime, number, bool, select, reference:Entity
	Label   string            `yaml:"label"`   // display label; falls back to Name
	Labels  map[string]string `yaml:"labels"`  // per-language labels (lang code → translation)
	Options []string          `yaml:"options"` // for type: select
	// ChoiceShowDeleted — для reference-параметра: показывать ли в выборе
	// помеченные на удаление (`choice_show_deleted`). nil — показывать с
	// отметкой: параметр отчёта ищет по истории, а не вводит данные.
	ChoiceShowDeleted *bool `yaml:"choice_show_deleted"`
	// ChoiceMultiple accepts a list of catalog references for an IN condition.
	ChoiceMultiple bool `yaml:"choice_multiple,omitempty"`
	// ChoiceOrderBy sets an ascending field order for this report's picker.
	ChoiceOrderBy string `yaml:"choice_order_by,omitempty"`
	// ChoiceFilter связывает ссылочный выбор с другими параметрами отчёта.
	ChoiceQuery       string   `yaml:"choice_query,omitempty"`
	ChoiceQueryParams []string `yaml:"choice_query_params,omitempty"`
	// Пустой ведущий параметр не ограничивает выбор (поиск по всем филиалам).
	ChoiceFilter []ParamChoiceFilter `yaml:"choice_filter,omitempty"`
	// ChoiceLabelSuffix — ссылочный реквизит, чья подпись добавляется в скобках.
	ChoiceLabelSuffix string `yaml:"choice_label_suffix,omitempty"`
	// Default — значение параметра, когда пользователь его не задал. Понимает ту
	// же грамматику подстановок, что параметры виджетов и регламентных заданий
	// ({{today}}, {{now|-7d}} и т.п.). Раньше линтер ключ `default` принимал, а
	// модель его не знала: отчёт с необязательной датой молча приходил пустым,
	// потому что «Срок < NULL» не выбирает ничего.
	//
	// Результат подстановки форматируется ПО ТИПУ параметра: `datetime` получает
	// момент со временем суток (2006-01-02T15:04:05), `date` и все прочие типы —
	// дату. Поэтому `{{now | minus_hours:6}}` у `datetime` отличается от
	// `{{now}}`, а у `date` усечение до даты — правило типа, а не потеря (#1204).
	Default string `yaml:"default"`
	// DefaultPredefined resolves an item by its metadata name in the parameter catalog.
	DefaultPredefined string           `yaml:"default_predefined,omitempty"`
	DefaultIfUserCard *UserCardDefault `yaml:"default_if_user_card,omitempty"`
	// SaveInPreset opts an editable reference into a named variant's parameter values.
	SaveInPreset bool `yaml:"save_in_preset,omitempty"`
	// PeriodEnd — значение календарной даты берётся концом дня (23:59:59),
	// как КонецПериода(…, День) в 1С. Нужен параметру «По»: документы и движения
	// хранят время суток, и «Дата <= &По» с полночью теряло всё, что было в этот
	// день после 00:00.
	PeriodEnd bool `yaml:"period_end"`
	// PeriodEndExclusive resolves a date to midnight starting the following day.
	// Use it with a strict less-than comparison against the timestamp column.
	PeriodEndExclusive bool `yaml:"period_end_exclusive,omitempty"`
	calendarLocation   *time.Location
	// VisibleWhen controls presentation only. Hidden values remain independent
	// and are still submitted/validated; the server query chooses its own bounds.
	VisibleWhen *ParamVisibility `yaml:"visible_when,omitempty"`
	// FormHidden keeps a parameter available to existing callers without an editable control.
	FormHidden bool `yaml:"form_hidden,omitempty"`
	// DefaultOnRun omits a hidden parameter from the form submission so its
	// default is resolved on each run and retained in the result's export links.
	DefaultOnRun bool `yaml:"default_on_run,omitempty"`
	// FormFilter places the existing typed parameter in the filter section.
	FormFilter bool `yaml:"form_filter,omitempty"`
	// FormReferenceChoice combines typed alternatives in a single report input.
	FormReferenceChoice string `yaml:"form_reference_choice,omitempty"`
	// Context is a trusted server binding, not an editable/default form value.
	Context *ParamContext `yaml:"context,omitempty"`
	// Enhanced changes the input control while keeping the parameter value and type.
	Enhanced ParamEnhancements `yaml:"enhanced,omitempty"`
}

type ParamEnhancements struct {
	DateOnly bool `yaml:"date_only,omitempty"`
}

// ShowDateOnly uses a calendar input while retaining the type of the request parameter.
func (p Param) ShowDateOnly() bool {
	return p.Enhanced.DateOnly && (p.Type == "string" || p.Type == "datetime")
}

type ParamChoiceFilter struct {
	Field                 string `yaml:"field,omitempty"`
	Param                 string `yaml:"param,omitempty"`
	ExcludeIfReferencedBy string `yaml:"exclude_if_referenced_by,omitempty"`
}

// FormPeriod groups two date parameters in the report's period chooser.
type FormPeriod struct {
	Label string `yaml:"label"`
	Start string `yaml:"start"`
	End   string `yaml:"end"`
}

const DefaultTabularViewCells = 100_000
const MaxTabularViewCells = 250_000

type DisplayDisclosure struct {
	Role         string   `yaml:"role"`
	Flags        []string `yaml:"flags"`
	ExcludeIfSet []string `yaml:"exclude_if_set"`
	Fields       []string `yaml:"fields"`
}

type Report struct {
	ResultDisplayDisclosure *DisplayDisclosure `yaml:"result_display_disclosure,omitempty"`
	// CalendarTimezone is the IANA zone for calendar parameters and output dates.
	CalendarTimezone string `yaml:"calendar_timezone,omitempty"`
	calendarLocation *time.Location
	FormPeriod       *FormPeriod       `yaml:"form_period,omitempty"`
	FormHideVariants bool              `yaml:"form_hide_variants,omitempty"`
	FormInlineSheets bool              `yaml:"form_inline_sheets,omitempty"`
	FormActions      *FormActions      `yaml:"form_actions,omitempty"`
	Name             string            `yaml:"name"`
	Title            string            `yaml:"title"`
	Titles           map[string]string `yaml:"titles"`
	Params           []Param           `yaml:"params"`
	// PostgresDisableJIT applies only while reading the built-in report's fixed query.
	PostgresDisableJIT bool   `yaml:"postgres_disable_jit,omitempty"`
	Query              string `yaml:"query"`
	ChartProc          string `yaml:"chart_proc"`
	ResultProc         string `yaml:"result_proc,omitempty"`
	// ResultDisplayFields is trusted built-in renderer metadata, never a request option.
	// Each role names document fields allowed in a dedicated detail projection.
	ResultDisplayFields map[string][]string `yaml:"result_display_fields,omitempty"`
	// TabularViewCells opts a built-in report into a larger interactive sheet.
	TabularViewCells int `yaml:"tabular_view_cells,omitempty"`
	// MandatoryReadExceptRoles applies only in this built-in report.
	MandatoryReadExceptRoles []string `yaml:"mandatory_read_except_roles,omitempty"`
	// MandatoryReadEnforceRoles applies the project scope even when these
	// roles have an exemption for ordinary application queries.
	MandatoryReadEnforceRoles []string `yaml:"mandatory_read_enforce_roles,omitempty"`
	// SourceRead permits a built-in result procedure to query its listed sources
	// for the named roles. It grants no direct object permission.
	SourceRead map[string][]string `yaml:"source_read,omitempty"`
	// SourceReadWithoutMandatoryScope names a subset of SourceRead for each role.
	// Only result procedure queries use the exception. Role policies still apply.
	SourceReadWithoutMandatoryScope map[string][]string `yaml:"source_read_without_mandatory_scope,omitempty"`
	// FixedQuerySourceRead grants access to explicitly named sources of the
	// built-in report query, including separately named table parts.
	FixedQuerySourceRead map[string][]string `yaml:"fixed_query_source_read,omitempty"`
	// Only the built-in query with a server-bound scope guard can use these sources.
	FixedQueryReadWithoutMandatoryScope map[string][]string `yaml:"fixed_query_read_without_mandatory_scope,omitempty"`
	// FixedQueryCatalogScopeExceptions names readable catalogs whose mandatory
	// scope is omitted only while compiling the built-in report's base query.
	FixedQueryCatalogScopeExceptions map[string][]string `yaml:"fixed_query_catalog_scope_exceptions,omitempty"`
	// RenderedQuerySourceRead applies when a fixed query feeds a tabular result
	// renderer. It gives no access to the query's raw rows or to DSL queries.
	RenderedQuerySourceRead map[string][]string `yaml:"rendered_query_source_read,omitempty"`
	// FixedQueryInternalFields names fields used internally by the project query.
	// It leaves output masking, ordinary DSL queries and source access in force.
	FixedQueryInternalFields []string        `yaml:"fixed_query_internal_fields,omitempty"`
	Composition              *Composition    `yaml:"composition"`          // nil = плоская таблица (старое поведение)
	Variants                 []ReportVariant `yaml:"variants"`             // именованные компоновки и источники данных
	Drilldowns               []Drilldown     `yaml:"drilldowns,omitempty"` // trusted root metadata, shared by variants

	// ComparePhoneField opts a project report's result procedure into request-local comparison.
	ComparePhoneField string `yaml:"compare_phone_field,omitempty"`
	// CompareRequestPhones enables the protected predicate in the native request-match report.
	CompareRequestPhones bool `yaml:"compare_request_phones,omitempty"`

	// OutputFormat — предпочтительный формат выгрузки отчёта (issue #218): пусто|html
	// (интерактивный просмотр + кнопки Excel/PDF), pdf, excel или совместимый
	// legacy-синоним excel_html. Реальная выгрузка идёт через /ui/report/<name>/pdf
	// и /excel независимо от этого поля; формат лишь подсказывает приоритет в UI.
	OutputFormat string `yaml:"output_format,omitempty"`

	// External помечает отчёт из внешнего контура (таблица _ext_reports),
	// а не из конфигурации проекта. Заполняется программно при загрузке;
	// в YAML не сериализуется.
	External bool `yaml:"-"`
}

// AllowsRequestPhoneJoin binds the comparison to the opted-in project report.
// The external flag is set by the loader and cannot be overridden in YAML.
func (r *Report) AllowsRequestPhoneJoin() bool {
	return r.CompareRequestPhones && !r.External && r.ResultProc == "" && (strings.EqualFold(r.Name, "А_ЗаявкиПоНомеруТелефона") || strings.EqualFold(r.Name, "А_ВсеЗвонкиПоЗаявке") ||
		strings.EqualFold(r.Name, "А_РепликиРасшифровкиПоЗаявке"))
}

// FormActions configures the action row below the report parameters.
type FormActions struct {
	PrimaryBackground string              `yaml:"primary_background,omitempty"`
	Cancel            bool                `yaml:"cancel,omitempty"`
	Links             []FormActionLink    `yaml:"links,omitempty"`
	Settings          *FormActionSettings `yaml:"settings,omitempty"`
	Write             *FormActionWrite    `yaml:"write,omitempty"`
	RememberParams    []string            `yaml:"remember_params,omitempty"`
	ExclusiveFlags    [][2]string         `yaml:"exclusive_flags,omitempty"`
}

// FormActionSettings adds a managed processor as a settings tab on the report.
type FormActionSettings struct {
	Processor          string `yaml:"processor"`
	ReportParameter    string `yaml:"report_parameter"`
	ProcessorParameter string `yaml:"processor_parameter"`
}

type FormActionLink struct {
	Label     string `yaml:"label"`
	Target    string `yaml:"target"`
	AdminOnly bool   `yaml:"admin_only,omitempty"`
}

// FormActionWrite uses the evaluated report rows in an explicit POST action.
// Register supplies the required write permission and the default destination.
type FormActionWrite struct {
	Label        string `yaml:"label"`
	Procedure    string `yaml:"procedure"`
	Register     string `yaml:"register"`
	EnabledBy    string `yaml:"enabled_by"`
	StayOnReport bool   `yaml:"stay_on_report,omitempty"`
}

// ReportVariant — именованный вариант компоновки и данных отчёта. Пустой Query
// наследует основной запрос; Filters задают постоянный отбор до лимита строк.
// Пустой выбор соответствует основному запросу и блоку composition.
type ReportVariant struct {
	Name        string       `yaml:"name"`
	Composition *Composition `yaml:"composition"`
	Query       string       `yaml:"query,omitempty"`
	// An omitted ResultProc inherits the report's renderer; an empty one uses ordinary composition.
	ResultProc    *string           `yaml:"result_proc,omitempty"`
	ParamDefaults map[string]string `yaml:"param_defaults,omitempty"`
	Filters       []VariantFilter   `yaml:"filters,omitempty"`
}

// ParamsForVariant returns the report's parameters with the selected variant's
// defaults. A present empty string clears an inherited default.
func (r *Report) ParamsForVariant(name string) []Param {
	if name == "" {
		return r.Params
	}
	for _, variant := range r.Variants {
		if variant.Name != name || len(variant.ParamDefaults) == 0 {
			continue
		}
		params := slices.Clone(r.Params)
		for i := range params {
			if value, ok := variant.ParamDefaults[params[i].Name]; ok {
				params[i].Default = value
				params[i].DefaultIfUserCard = nil
				params[i].DefaultPredefined = ""
			}
		}
		return params
	}
	return r.Params
}

// WithVariantRenderer selects a configured procedure without changing the shared report.
func (r *Report) WithVariantRenderer(name string) *Report {
	for _, variant := range r.Variants {
		if name != "" && variant.Name == name && variant.ResultProc != nil {
			selected := *r
			selected.ResultProc = *variant.ResultProc
			return &selected
		}
	}
	return r
}

// Composition описывает настройки компоновки данных отчёта.
type Composition struct {
	// GroupRowNumber numbers displayed detail rows within each final group.
	GroupRowNumber bool `yaml:"group_row_number,omitempty"`
	// GeneratedHeading is the optional report caption with the author and generation time.
	GeneratedHeading string     `yaml:"generated_heading,omitempty"`
	Groupings        []string   `yaml:"groupings"`
	GroupingLevels   [][]string `yaml:"-" json:",omitempty"`
	// GroupingKeys contains internal projections used solely as row group identities.
	GroupingKeys map[string]string `yaml:"grouping_keys,omitempty" json:"-"`
	// GroupingOrder supplies typed ranks when a grouping is a text projection.
	GroupingOrder map[string]GroupingOrderField `yaml:"grouping_order,omitempty" json:"-"`
	// ReferenceGroupings groups these projected references by UUID and displays their authorized labels.
	ReferenceGroupings []string  `yaml:"reference_groupings,omitempty" json:",omitempty"`
	Columns            []string  `yaml:"columns"` // непусто = режим кросс-таблицы: измерения в колонки
	Measures           []Measure `yaml:"measures"`
	MeasuresEdited     bool      `yaml:"-" json:",omitempty"`
	// DistinctMeasureKeys maps a measure to a projected identity. Only trusted
	// metadata sets it, including for measures selected by older presets.
	DistinctMeasureKeys map[string]string `yaml:"distinct_measure_keys,omitempty" json:"-"`
	// InternalFields are query projections reserved for computing the report.
	InternalFields []string  `yaml:"internal_fields,omitempty" json:"-"`
	Totals         Totals    `yaml:"totals"`
	Detail         bool      `yaml:"detail"`
	Sort           []SortKey `yaml:"sort"`
	// ReferenceOrder is resolved per execution from authorized catalog records.
	ReferenceOrder map[string]*ReferenceRanks `yaml:"-" json:"-"`
	Conditional    []CondRule                 `yaml:"conditional"`
	Appearance     Appearance                 `yaml:"appearance"` // общее оформление вывода (линии, зебра)
	Chart          *ChartSpec                 `yaml:"chart"`
	DetailLink     string                     `yaml:"detail_link"`   // поле строки с UUID регистратора/ссылки
	DetailEntity   string                     `yaml:"detail_entity"` // имя сущности для перехода по ссылке
	// DetailFields — поля детальной записи (аналог «Выбранных полей» 1С):
	// колонки, которые в строке детализации показывают значения записи
	// (номер, наименование, даты), а в строках групп и итогов пусты.
	DetailFields []DetailField `yaml:"detail_fields,omitempty"`
	// DetailRequiredField skips placeholder detail rows while retaining them in totals.
	DetailRequiredField string `yaml:"detail_required_field,omitempty" json:"-"`
	// Formats — формат подписи значения группировки или колонки кросс-таблицы,
	// строкой Формат() 1С (как «Формат» поля схемы СКД): {Месяц: "ДФ='ММММ гг'"}
	// → «Сентябрь 26». Меняет только подпись: группировка и сортировка — по
	// значению.
	Formats map[string]string `yaml:"formats,omitempty"`
	// ColumnGroupTotals — в кросс-таблице с несколькими группировками колонок
	// после подколонок каждого значения верхней группировки идёт её итог
	// (1С: РасположениеГруппировки = Конец).
	ColumnGroupTotals bool `yaml:"column_group_totals,omitempty"`
	// RowTotals — общий итог строки справа в кросс-таблице; nil = выводится,
	// false = нет (1С: ГоризонтальноеРасположениеОбщихИтогов = Нет).
	RowTotals *bool `yaml:"row_totals,omitempty"`
}

type GroupingOrderField struct {
	Field string `yaml:"field"`
	Text  bool   `yaml:"text,omitempty"`
}

// ReferenceRanks preserves the distinction between reference and text grouping.
type ReferenceRanks struct {
	ByID    map[uuid.UUID]ReferenceRank
	ByLabel map[string]ReferenceRank
}

// ReferenceRank orders a visible group by its typed order field.
type ReferenceRank struct {
	Value any
	Text  bool
}

// Levels returns the selected fields at each level, preserving legacy flat nesting.
func (c Composition) Levels() [][]string {
	if len(c.GroupingLevels) > 0 {
		return c.GroupingLevels
	}
	levels := make([][]string, len(c.Groupings))
	for i, field := range c.Groupings {
		levels[i] = []string{field}
	}
	return levels
}

// InternalField reports whether the runtime settings should offer the field.
func (c *Composition) InternalField(field string) bool {
	if c != nil {
		for _, order := range c.GroupingOrder {
			if strings.EqualFold(order.Field, field) {
				return true
			}
		}
		for _, name := range c.InternalFields {
			if strings.EqualFold(name, field) {
				return true
			}
		}
	}
	return false
}

// IsGroupingKeyColumn marks a projection that only identifies a displayed group.
func (c *Composition) IsGroupingKeyColumn(column string) bool {
	if c != nil {
		for _, order := range c.GroupingOrder {
			if strings.EqualFold(order.Field, column) {
				return true
			}
		}
		for _, name := range c.GroupingKeys {
			if strings.EqualFold(name, column) {
				return true
			}
		}
	}
	return false
}

// ShowRowTotals — выводить ли общий итог строки справа в кросс-таблице.
func (c *Composition) ShowRowTotals() bool { return c == nil || c.RowTotals == nil || *c.RowTotals }

// DetailField — колонка детальной записи отчёта: поле строки запроса и
// заголовок (пустой = имя поля).
type DetailField struct {
	Field string `yaml:"field"`
	Title string `yaml:"title,omitempty"`
}

// Measure описывает измеримый показатель (поле + агрегат) в компоновке.
type Measure struct {
	Field  string `yaml:"field"`
	Agg    string `yaml:"agg"` // sum|count|count_distinct|avg|min|max ("" = sum)
	Title  string `yaml:"title"`
	Align  string `yaml:"align"`  // left|right|center ("" = right)
	Format string `yaml:"format"` // "" | "#,##0.00" | "#,##0" | "0.0%" и т.п.
	Expr   string `yaml:"expr"`   // непустое = вычисляемый показатель (DSL-выражение по другим полям)
	// Scope limits resource values to named row groupings, $grand and/or $detail.
	// Empty means every level, preserving existing reports.
	Scope []string `yaml:"scope,omitempty" json:",omitempty"`
	// NullWhenEmpty keeps SUM empty if there are no numeric inputs.
	NullWhenEmpty bool                 `yaml:"null_when_empty,omitempty" json:",omitempty"`
	Calculations  []MeasureCalculation `yaml:"calculations,omitempty" json:",omitempty"`
	DistinctKey   string               `yaml:"-" json:"-"` // resolved by the composer from DistinctMeasureKeys
}

// Totals управляет выводом итогов в отчёте.
type Totals struct {
	Grand     bool `yaml:"grand"`
	Subtotals bool `yaml:"subtotals"`
}

// SortKey задаёт поле и направление сортировки.
type SortKey struct {
	Field string `yaml:"field"`
	Dir   string `yaml:"dir"` // asc|desc
}

// CondRule описывает правило условного оформления строки или ячейки.
type CondRule struct {
	When  string    `yaml:"when"`
	Field string    `yaml:"field"` // "" = вся строка
	Style CellStyle `yaml:"style"`
}

// CellStyle определяет стиль ячейки для условного оформления.
type CellStyle struct {
	Color      string `yaml:"color"`
	Background string `yaml:"background"`
	Bold       bool   `yaml:"bold"`
	Italic     bool   `yaml:"italic"`
}

// Appearance — общее оформление вывода компоновки (план 71): свойства всей
// таблицы, не зависящие от условий (в отличие от Conditional). Нулевое значение
// = исторический вид (горизонтальные линии, без зебры) — существующие отчёты не
// меняются. Lines: "" или "horizontal" — только нижние границы (как было);
// "vertical" — только вертикальные; "both" — полная сетка; "none" — без линий.
//
// CollapseTo — начальное состояние групп при открытии отчёта (issue #575):
// уровни 0..N развёрнуты, глубже — свёрнуто. 0 — видны только группы верхнего
// уровня со своими итогами. nil (ключа нет) — всё развёрнуто, как было. Поле
// указательное именно поэтому: `collapse_to: 0` — осмысленное значение, и от
// «не задано» его надо отличать.
type Appearance struct {
	Lines      string `yaml:"lines" json:"lines,omitempty"`
	Zebra      bool   `yaml:"zebra" json:"zebra,omitempty"`
	CollapseTo *int   `yaml:"collapse_to,omitempty" json:"collapse_to,omitempty"`
}

// ChartSpec задаёт параметры диаграммы, встроенной в отчёт.
type ChartSpec struct {
	Type     string   `yaml:"type"` // bar|line|pie
	Category string   `yaml:"category"`
	Series   []string `yaml:"series"`
}

// DisplayLabel возвращает подпись параметра с учётом языка.
func (p *Param) DisplayLabel(lang string) string {
	if lang != "" {
		if v, ok := p.Labels[lang]; ok && v != "" {
			return v
		}
	}
	if p.Label != "" {
		return p.Label
	}
	return p.Name
}

// DisplayName возвращает заголовок отчёта с учётом языка.
func (r *Report) DisplayName(lang string) string {
	if lang != "" {
		if v, ok := r.Titles[lang]; ok && v != "" {
			return v
		}
	}
	if r.Title != "" {
		return r.Title
	}
	return r.Name
}

// ActiveComposition возвращает компоновку выбранного варианта по его имени.
// Пустое имя или несовпадение → основной composition (вариант по умолчанию).
func (r *Report) ActiveComposition(name string) *Composition {
	if name != "" {
		for i := range r.Variants {
			if r.Variants[i].Name == name {
				return r.Variants[i].Composition
			}
		}
	}
	return r.Composition
}

func LoadFile(path string) (*Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseBytes(data)
}

// ParseBytes разбирает YAML отчёта из памяти (без файла). Нужна для внешних
// отчётов, хранящихся в БД (см. internal/extform).
func ParseBytes(data []byte) (*Report, error) {
	var r Report
	if err := yaml.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	if r.TabularViewCells != 0 && (r.TabularViewCells < DefaultTabularViewCells || r.TabularViewCells > MaxTabularViewCells) {
		return nil, fmt.Errorf("tabular_view_cells: expected %d to %d", DefaultTabularViewCells, MaxTabularViewCells)
	}
	if r.CalendarTimezone != "" {
		location, err := time.LoadLocation(r.CalendarTimezone)
		if err != nil || r.CalendarTimezone == "Local" {
			return nil, fmt.Errorf("calendar_timezone: invalid explicit IANA time zone %q", r.CalendarTimezone)
		}
		r.calendarLocation = location
	}
	for i := range r.Params {
		p := &r.Params[i]
		if p.PeriodEndExclusive && (p.Type != "date" || p.PeriodEnd || p.Context != nil) {
			return nil, fmt.Errorf("parameter %q: period_end_exclusive requires an editable date without period_end", p.Name)
		}
		p.calendarLocation = r.calendarLocation
	}
	for _, variant := range r.Variants {
		for name := range variant.ParamDefaults {
			if !slices.ContainsFunc(r.Params, func(param Param) bool { return param.Name == name && param.Context == nil }) {
				return nil, fmt.Errorf("variant %q: default for unknown or server-bound parameter %q", variant.Name, name)
			}
		}
	}
	return &r, nil
}

// CalendarLocation returns the location used by composition and tabular report scripts.
func (r *Report) CalendarLocation() *time.Location {
	if r.calendarLocation != nil {
		return r.calendarLocation
	}
	return time.Local
}

func (r *Report) HasSavedParams() bool {
	return !r.External && slices.ContainsFunc(r.Params, func(p Param) bool { return p.SaveInPreset })
}
