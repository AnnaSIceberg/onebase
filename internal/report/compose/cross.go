package compose

// cross.go — режим кросс-таблицы (pivot): измерения spec.Groupings разворачиваются
// в строки, spec.Columns — в колонки, на пересечении агрегируются spec.Measures.
// Режим включается, когда spec.Columns непуст (диспетчеризация — в обработчике).
// Ядро переиспользует aggregate/aggMeasure/normalizeGroupKey/alignRowKeys обычного
// режима, поэтому вычисляемые показатели (Expr) и регистронезависимость работают
// одинаково.

import (
	"sort"
	"strconv"
	"strings"

	"github.com/ivantit66/onebase/internal/report"
)

// CrossCol — колонка кросс-таблицы: путь значений по измерениям spec.Columns
// (для многоуровневых колонок) плюс показатель. При нескольких показателях один
// путь даёт по колонке на каждый показатель.
type CrossCol struct {
	Path    []any  `json:"path"`    // значения по spec.Columns; len == len(spec.Columns)
	Measure string `json:"measure"` // Field показателя (для подписи/формата)
	// MeasureIdx — индекс показателя в spec.Measures. Колонка/ячейка ключуются
	// по индексу, а не по Field (issue #17): два показателя с одинаковым Field,
	// но разным Agg/Expr (например sum(Сумма) и avg(Сумма)) — это РАЗНЫЕ колонки;
	// при ключевании по Field второй затирал бы первый.
	MeasureIdx int `json:"measure_idx"`
	// Subtotal — итог значения верхних группировок колонок (Path короче
	// spec.Columns): composition.column_group_totals.
	Subtotal bool `json:"subtotal,omitempty"`
}

// Key — стабильный строковый ключ колонки (ключ в CrossRow.Cells / RowTotal).
func (c CrossCol) Key() string { return colKey(c.Path, c.MeasureIdx) }

// CrossRow — узел дерева строковых группировок кросс-таблицы. Cells хранит
// агрегаты показателей по каждой колонке (ключ = CrossCol.Key()). Промежуточный
// узел несёт подытоги по своему поддереву и Children; лист — только Cells.
type CrossRow struct {
	Field          string                      `json:"field"`
	Key            any                         `json:"key"`
	ReferenceGroup bool                        `json:"-"`
	Count          int                         `json:"count"`
	Cells          map[string]any              `json:"cells"`
	Styles         map[string]report.CellStyle `json:"styles,omitempty"` // ключ = CrossCol.Key() → оформление ячейки
	// Total — итог строки по всем колонкам (колонка «Итого» справа, как в СКД
	// 1С); ключ = CrossTotalKey(индекс показателя). Считается по исходным
	// строкам группы, а не суммой ячеек: среднее и «количество различных» по
	// строке не равны сумме по колонкам.
	Total    map[string]any `json:"total,omitempty"`
	Children []*CrossRow    `json:"children,omitempty"`
	// sortValues — как Group.sortValues: поля сортировки вне группировок.
	sortValues map[string]any
}

// CrossTotalKey — ключ итога строки (CrossRow.Total, CrossResult.GrandTotal)
// для показателя с индексом measureIdx.
func CrossTotalKey(measureIdx int) string { return "#" + strconv.Itoa(measureIdx) }

// CrossResult — результат компоновки в режиме кросс-таблицы.
type CrossResult struct {
	Columns  []string       `json:"columns"`   // имена измерений-колонок (spec.Columns) — для шапки
	Cols     []CrossCol     `json:"cols"`      // упорядоченные колонки (путь × показатель)
	Rows     []*CrossRow    `json:"rows"`      // дерево строк (верхний уровень)
	RowTotal map[string]any `json:"row_total"` // итог по каждой колонке (ключ = CrossCol.Key())
	Grand    map[string]any `json:"grand"`     // aggregate of original rows across both axes
	// GrandTotal — правый нижний угол: итог по всем строкам и колонкам, ключ =
	// CrossTotalKey(индекс показателя).
	GrandTotal map[string]any `json:"grand_total,omitempty"`
	RowCount   int            `json:"row_count"`
	Capped     bool           `json:"capped"`
	// Warnings — runtime-проблемы компоновки (ошибки вычисляемых показателей и
	// условий оформления), как в обычном своде Result.Warnings (issue #26).
	// Прежде кросс-режим их молча терял. Дедуплицированы.
	Warnings []string `json:"warnings,omitempty"`
}

// ComposeCross строит кросс-таблицу: измерения spec.Groupings — в строки,
// spec.Columns — в колонки, на пересечении — агрегаты spec.Measures.
func ComposeCross(rows []Row, spec report.Composition, ev Evaluator) (*CrossResult, error) {
	return ComposeCrossN(rows, spec, ev, DefaultMaxRows)
}

// ComposeCrossN — ComposeCross с явным потолком строк (как ComposeN).
func ComposeCrossN(rows []Row, spec report.Composition, ev Evaluator, maxRows int) (*CrossResult, error) {
	if err := validateCalculations(spec); err != nil {
		return nil, err
	}
	spec.Measures = distinctMeasures(spec)
	rows = alignRowKeys(rows, spec)
	res := &CrossResult{Columns: spec.Columns, RowCount: len(rows)}
	if maxRows > 0 && len(rows) > maxRows {
		rows = rows[:maxRows]
		res.Capped = true
		res.RowCount = maxRows
	}
	wc := &warnCollector{}
	res.Cols = crossColumns(rows, spec)
	res.Grand = aggregate(rows, spec.Measures, ev, wc)
	ctx := crossContext{grand: res.Grand}
	for _, col := range res.Cols {
		if col.MeasureIdx != 0 {
			continue
		}
		if col.Subtotal {
			ctx.groupPaths = append(ctx.groupPaths, col.Path)
		} else {
			ctx.paths = append(ctx.paths, col.Path)
		}
	}
	res.Rows = buildCrossRows(rows, spec, spec.Levels(), ev, wc, ctx)
	res.RowTotal = crossCells(rows, spec, ev, wc, ctx)
	res.GrandTotal = crossTotals(rows, spec, ev, wc, ctx)
	res.Warnings = wc.msgs
	return res, nil
}

// colPath собирает путь значений колонки из строки по spec.Columns.
func colPath(r Row, spec report.Composition) []any {
	p := make([]any, len(spec.Columns))
	for i, c := range spec.Columns {
		p[i] = normalizeGroupKey(r[c])
	}
	return p
}

// pathKey — стабильный ключ пути значений колонки.
func pathKey(path []any) string {
	parts := make([]string, len(path))
	for i, p := range path {
		parts[i] = toStr(p)
	}
	return strings.Join(parts, "\x1f")
}

// colKey — ключ ячейки: путь колонки + индекс показателя. В пределах одного
// отчёта len(path) одинаков для всех колонок, поэтому коллизий путь/показатель
// нет. Индекс (а не Field) различает показатели с одинаковым Field, но разным
// агрегатом/выражением (issue #17).
func colKey(path []any, measureIdx int) string {
	return pathKey(path) + "\x1f#" + strconv.Itoa(measureIdx)
}

// comparePaths сравнивает пути колонок поэлементно через compareVals
// (числа как decimal, иначе строки). Более короткий путь считается меньшим.
func comparePaths(a, b []any) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if c := compareVals(a[i], b[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	}
	return 0
}

// crossColumns собирает уникальные пути колонок в порядке появления и
// разворачивает их в список CrossCol (путь × каждый показатель).
func crossColumns(rows []Row, spec report.Composition) []CrossCol {
	seen := map[string]bool{}
	var paths [][]any
	for _, r := range rows {
		p := colPath(r, spec)
		k := pathKey(p)
		if !seen[k] {
			seen[k] = true
			paths = append(paths, p)
		}
	}
	// Порядок колонок — по значению пути (числа как decimal, иначе строки),
	// чтобы он не зависел от порядка строк в выборке. Для корректной календарной
	// сортировки период-измерение должно иметь сортируемое значение (дата/число/ISO).
	sort.SliceStable(paths, func(i, j int) bool {
		if len(spec.ReferenceOrder) != 0 {
			for k, field := range spec.Columns {
				ranks := spec.ReferenceOrder[strings.ToLower(field)]
				if c := compareReferenceLabels(ranks, paths[i][k], paths[j][k]); c != 0 {
					return c < 0
				}
			}
			return false
		}
		return comparePaths(paths[i], paths[j]) < 0
	})
	cols := make([]CrossCol, 0, len(paths)*len(spec.Measures))
	add := func(p []any, subtotal bool) {
		for mi, m := range spec.Measures {
			cols = append(cols, CrossCol{Path: p, Measure: m.Field, MeasureIdx: mi, Subtotal: subtotal})
		}
	}
	for i, p := range paths {
		add(p, false)
		if !spec.ColumnGroupTotals {
			continue
		}
		// Итог префикса — после его последней подколонки, от глубокого к
		// верхнему: «2026 / Янв, 2026 / Фев, 2026 / Итого».
		for k := len(p) - 1; k >= 1; k-- {
			if i+1 < len(paths) && comparePaths(paths[i+1][:k], p[:k]) == 0 {
				break
			}
			add(append([]any(nil), p[:k]...), true)
		}
	}
	return cols
}

// buildCrossRows строит дерево строк по spec.Groupings; на каждом узле
// агрегирует показатели по колонкам (crossCells по строкам узла). Сиблинги
// каждого уровня сортируются по spec.Sort (issue #27): прежде строки шли строго
// в порядке выборки, тогда как колонки уже сортировались — несимметрично.
func buildCrossRows(rows []Row, spec report.Composition, levels [][]string, ev Evaluator, wc *warnCollector, ctx crossContext) []*CrossRow {
	if len(levels) == 0 {
		return nil
	}
	field := levels[0][0]
	buckets := reportGroupBuckets(rows, spec, levels[0])
	out := make([]*CrossRow, 0, len(buckets))
	for _, bucket := range buckets {
		rowCtx := ctx
		rowCtx.level = field
		cells, styles := crossAgg(bucket.rows, spec, ev, wc, rowCtx)
		label, reference := bucket.label, bucket.reference
		cr := &CrossRow{
			Field:          field,
			Key:            label,
			ReferenceGroup: reference,
			Count:          len(bucket.rows),
			Cells:          cells,
			Styles:         styles,
			Total:          crossTotals(bucket.rows, spec, ev, wc, rowCtx),

			sortValues: sortFieldValues(bucket.rows, spec),
		}
		if bucket.values != nil {
			if cr.sortValues == nil {
				cr.sortValues = make(map[string]any)
			}
			for name, value := range bucket.values {
				cr.sortValues[name] = value
			}
		}
		if len(levels) > 1 {
			cr.Children = buildCrossRows(bucket.rows, spec, levels[1:], ev, wc, ctx)
		}
		out = append(out, cr)
	}
	if !hasReferenceOrder(spec, levels[0]) {
		sortCrossRows(out, spec)
	}
	return out
}

// sortCrossRows сортирует сиблингов одного уровня дерева по spec.Sort. В
// кросс-таблице у строки нет field-keyed подытогов (ячейки ключуются по колонке),
// поэтому сортировка применяется к ключу группировки строки: правило с
// Field == поле этого уровня (cr.Field) задаёт порядок по cr.Key. Правила по
// другим полям/показателям на данном уровне игнорируются (как в sortGroups,
// где недоступное поле пропускается через continue).
func sortCrossRows(rows []*CrossRow, spec report.Composition) {
	if len(spec.Sort) == 0 || len(rows) == 0 {
		return
	}
	field := rows[0].Field
	sort.SliceStable(rows, func(i, j int) bool {
		for _, sk := range spec.Sort {
			vi, vj := rows[i].Key, rows[j].Key
			if value, ok := rows[i].sortValues[sk.Field]; ok {
				vi, vj = value, rows[j].sortValues[sk.Field]
			} else if sk.Field != field {
				continue
			}
			if c := compareVals(vi, vj); c != 0 {
				if sk.Dir == "desc" {
					return c > 0
				}
				return c < 0
			}
		}
		return false
	})
}

// crossTotals агрегирует показатели подмножества строк без разбиения по
// колонкам — итог строки кросс-таблицы. Область показателя (InScope/AtLevel) и
// вычисляемые показатели — как в ячейках того же уровня.
func crossTotals(rows []Row, spec report.Composition, ev Evaluator, wc *warnCollector, ctx crossContext) map[string]any {
	level := ctx.level
	if level == "" {
		level = report.MeasureScopeGrand
	}
	agg := aggregateContext(rows, spec.Measures, ev, wc, measureContext{grand: ctx.grand, level: level, grandSelf: ctx.level == ""})
	out := make(map[string]any, len(spec.Measures))
	for mi, m := range spec.Measures {
		key := CrossTotalKey(mi)
		if !m.InScope(level) {
			out[key] = nil
			continue
		}
		m = m.AtLevel(level)
		if m.Expr != "" {
			out[key] = agg[m.Field]
		} else {
			out[key] = aggMeasureAtLevel(rows, m, level, wc)
		}
	}
	return out
}

// crossCells агрегирует показатели по каждому пути колонки (без оформления) —
// для итоговой строки RowTotal.
func crossCells(rows []Row, spec report.Composition, ev Evaluator, wc *warnCollector, ctx crossContext) map[string]any {
	cells, _ := crossAgg(rows, spec, ev, wc, ctx)
	return cells
}

// crossAgg агрегирует показатели по каждому пути колонки внутри подмножества
// строк и вычисляет условное оформление ячеек. Вычисляемые показатели (Expr)
// работают так же, как в обычном режиме (через общий aggregate). Стиль ячейки
// (путь, показатель) = правило на этот показатель, иначе правило на всю строку
// (Field "") — по значениям агрегатов данного пути.
//
// Ячейки/стили ключуются по ИНДЕКСУ показателя (issue #17): два показателя с
// одинаковым Field, но разным Agg (sum/avg) дают разные значения и не должны
// схлопываться. Поэтому значение каждого показателя берём независимо: обычные —
// через aggMeasure по индексу, вычисляемые (Expr) — из field-keyed карты
// aggregate (зависимости Expr разрешаются по имени поля, как и раньше).
//
// wc собирает предупреждения исполнения показателей/условий (issue #26): прежде
// кросс-режим терял их (wc=nil) — теперь они прокидываются в CrossResult.Warnings.
type crossContext struct {
	grand Row
	paths [][]any
	// groupPaths — префиксы колонок с итогом группы (column_group_totals): в
	// цепочку «предыдущая/первая колонка» относительных показателей не входят.
	groupPaths [][]any
	level      string
}

func crossAgg(rows []Row, spec report.Composition, ev Evaluator, wc *warnCollector, ctx crossContext) (map[string]any, map[string]report.CellStyle) {
	level := ctx.level
	if level == "" {
		level = report.MeasureScopeGrand
	}
	byPath := map[string][]Row{}
	for _, r := range rows {
		p := colPath(r, spec)
		k := pathKey(p)
		byPath[k] = append(byPath[k], r)
	}
	cells := map[string]any{}
	var styles map[string]report.CellStyle
	fill := crossFillCells(spec, ev, wc, level, cells, &styles)
	var previous, first Row
	for pi, p := range ctx.paths {
		k := pathKey(p)
		sub := byPath[k]
		if len(sub) == 0 {
			previous = nil
			continue
		}
		// agg — field-keyed: служит для вычисления Expr и условий оформления.
		agg := aggregateContext(sub, spec.Measures, ev, wc, measureContext{grand: ctx.grand, previous: previous, first: first, firstSelf: pi == 0, level: level})
		if pi == 0 {
			first = agg
		}
		previous = agg
		fill(p, sub, agg)
	}
	for _, p := range ctx.groupPaths {
		var sub []Row
		for _, r := range rows {
			if comparePaths(colPath(r, spec)[:len(p)], p) == 0 {
				sub = append(sub, r)
			}
		}
		if len(sub) == 0 {
			continue
		}
		fill(p, sub, aggregateContext(sub, spec.Measures, ev, wc, measureContext{grand: ctx.grand, level: level}))
	}
	return cells, styles
}

func crossFillCells(spec report.Composition, ev Evaluator, wc *warnCollector, level string, cells map[string]any, styles *map[string]report.CellStyle) func(p []any, sub []Row, agg Row) {
	return func(p []any, sub []Row, agg Row) {
		st := evalStyles(agg, spec, ev, wc)
		for mi, m := range spec.Measures {
			ck := colKey(p, mi)
			if !m.InScope(level) {
				cells[ck] = nil
				continue
			}
			m = m.AtLevel(level)
			if m.Expr != "" {
				// Вычисляемый показатель: значение уже посчитано в field-keyed agg.
				cells[ck] = agg[m.Field]
			} else {
				// Обычный показатель — считаем независимо по индексу, чтобы
				// показатели с одинаковым Field не затирали друг друга.
				cells[ck] = aggMeasureAtLevel(sub, m, level, wc)
			}
			if len(st) == 0 {
				continue
			}
			s, ok := st[m.Field]
			if !ok {
				s, ok = st[""]
			}
			if ok {
				if *styles == nil {
					*styles = map[string]report.CellStyle{}
				}
				(*styles)[ck] = s
			}
		}
	}
}
