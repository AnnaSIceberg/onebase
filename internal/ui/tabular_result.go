package ui

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/ivantit66/onebase/internal/format1c"
	"github.com/ivantit66/onebase/internal/metadata"
	reportpkg "github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/richtext"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/sheet"
	"github.com/ivantit66/onebase/internal/storage"
	"github.com/shopspring/decimal"
)

type tabularScope struct {
	Kind, Name, ID, Form, Field string
	CustomDrilldown             bool
	PlainRows, Compact          bool
	Period                      string
	ReportRows                  *int
	MandatoryRowSnapshot        [32]byte
}
type tabularResult struct {
	doc        *sheet.Document
	workbook   *workbookDownload
	owner      [32]byte
	scope      tabularScope
	expires    time.Time
	generation uint64
	viewCells  int
}

// Keep the same snapshot available while the user reviews the table and
// later downloads it, subject to the result store's capacity and access checks.
const tabularResultLifetime = time.Hour

var errLargeTabularStoreFull = errors.New("Достигнут предел хранения больших отчётов. Попробуйте позже или уточните период и отборы.")

type tabularResultStore struct {
	mu              sync.Mutex
	items           map[string]*tabularResult
	workbooks       map[string]*tabularResult
	workbookBytes   int
	reservedBooks   int
	workbookAnswers map[string]workbookAnswerTicket
}

func tabularOwner(r *http.Request) ([32]byte, error) {
	session := ""
	if c, e := r.Cookie("onebase_session"); e == nil {
		session = c.Value
	}
	if session == "" {
		if c, e := r.Cookie("onebase_tabular_view"); e == nil {
			session = c.Value
		}
	}
	if session == "" {
		return [32]byte{}, fmt.Errorf("session required")
	}
	// Includes current roles, masks, RLS attributes, admin and actor identity.
	data, err := json.Marshal(struct {
		Session string
		User    *auth.User
	}{session, auth.UserFromContext(r.Context())})
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(data), nil
}

func ensureTabularSession(w http.ResponseWriter, r *http.Request) error {
	if _, err := tabularOwner(r); err != nil {
		// Open-access deployments bind results to a private browser session.
		if auth.UserFromContext(r.Context()) != nil {
			return err
		}
		c := &http.Cookie{Name: "onebase_tabular_view", Value: uuid.NewString(), Path: "/ui", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode}
		http.SetCookie(w, c)
		r.AddCookie(c)
	}
	return nil
}

func ensureTabularOwner(w http.ResponseWriter, r *http.Request) ([32]byte, error) {
	if err := ensureTabularSession(w, r); err != nil {
		return [32]byte{}, err
	}
	return tabularOwner(r)
}

func (s *Server) publishTabular(w http.ResponseWriter, r *http.Request, scope tabularScope, doc *sheet.Document) (string, error) {
	if doc == nil {
		return "", nil
	}
	snapshot, err := s.prepareTabularSnapshot(scope, doc)
	if err != nil {
		return "", err
	}
	paths, err := s.publishTabularSnapshots(w, r, []*tabularResult{snapshot})
	if err != nil {
		return "", err
	}
	return paths[0], nil
}

func (s *Server) prepareTabularSnapshot(scope tabularScope, doc *sheet.Document) (*tabularResult, error) {
	maxRow, maxCol := doc.ContentBounds()
	// A wide advertising workbook can use 644 physical columns after
	// splitting the 1C grid. The rectangle and payload limits still bound
	// the result independently of its shape.
	const maxTabularColumns = 1024
	limit := reportpkg.DefaultTabularViewCells
	if scope.Kind == "report" {
		if rep := s.reg.GetReport(scope.Name); rep != nil && !rep.External && rep.TabularViewCells > limit {
			limit = min(rep.TabularViewCells, reportpkg.MaxTabularViewCells)
		}
	}
	viewCells := max(len(doc.Cells), (maxRow+1)*(maxCol+1))
	if maxRow > 20000 || maxCol >= maxTabularColumns || viewCells > limit {
		return nil, fmt.Errorf("табличный документ превышает предел просмотра")
	}
	bytes := 0
	for _, c := range doc.Cells {
		if c != nil {
			bytes += len(c.Text) + len(c.RichHTML) + len(c.Picture)
		}
	}
	if a := doc.HeaderArea; a != nil {
		if a.Top < 0 || a.Left < 0 || a.Rows() < 1 || a.Rows() > 20000 || a.Cols() < 1 || a.Cols() > 512 || a.Rows()*a.Cols() > 100000 {
			return nil, fmt.Errorf("некорректная повторяемая область")
		}
		for _, c := range a.Cells {
			if c != nil {
				bytes += len(c.Text) + len(c.RichHTML) + len(c.Picture)
			}
		}
	}
	if bytes > 8<<20 {
		return nil, fmt.Errorf("табличный документ превышает предел просмотра")
	}
	frozen := doc.Snapshot()
	payloadBytes, err := interpreter.FreezeTabularDrilldowns(frozen)
	if err != nil {
		return nil, err
	}
	if bytes+payloadBytes > 8<<20 {
		return nil, fmt.Errorf("табличный документ превышает предел просмотра")
	}
	for key, c := range frozen.Cells {
		if key.Row < 0 || key.Col < 0 || c.ColSpan > 512 || c.RowSpan > 20000 {
			return nil, fmt.Errorf("некорректная область табличного документа")
		}
		sanitizeTabularCell(c)
		// Freeze builder objects too: only immutable scalar values enter serializers.
		switch c.Value.(type) {
		case nil, string, bool, float64, float32, int, int64, int32, uint, uint64, time.Time, decimal.Decimal:
		default:
			c.Value = c.Text
		}
	}
	if frozen.HeaderArea != nil {
		for _, c := range frozen.HeaderArea.Cells {
			if c != nil {
				sanitizeTabularCell(c)
			}
		}
	}
	return &tabularResult{doc: frozen, scope: scope, viewCells: viewCells}, nil
}

func (s *Server) publishTabularSnapshots(w http.ResponseWriter, r *http.Request, snapshots []*tabularResult) ([]string, error) {
	owner, err := ensureTabularOwner(w, r)
	if err != nil {
		return nil, err
	}
	generation := s.reg.Generation()
	for _, snapshot := range snapshots {
		snapshot.owner = owner
		snapshot.generation = generation
	}
	tokens, err := s.tabularResults.admitSnapshots(snapshots)
	if err != nil {
		return nil, err
	}
	for i, token := range tokens {
		tabularLookupLog(r, token, "published")
		tokens[i] = "/ui/tabular/" + token
	}
	return tokens, nil
}

// Admit the whole result before changing the store. A later sheet cannot evict
// an already open export if any part of the workbook fails admission.
func (store *tabularResultStore) admitSnapshots(snapshots []*tabularResult) ([]string, error) {
	const maxOrdinarySnapshots = 16
	const maxLargeSnapshots = 3
	largeIncoming := 0
	for _, snapshot := range snapshots {
		if snapshot.viewCells > reportpkg.DefaultTabularViewCells {
			largeIncoming++
		}
	}
	ordinaryIncoming := len(snapshots) - largeIncoming
	if ordinaryIncoming > maxOrdinarySnapshots {
		return nil, fmt.Errorf("табличная книга превышает предел хранения")
	}

	store.mu.Lock()
	defer store.mu.Unlock()
	now := time.Now()
	largeStored := 0
	var expired, ordinary []string
	for token, snapshot := range store.items {
		switch {
		case now.After(snapshot.expires):
			expired = append(expired, token)
		case snapshot.viewCells > reportpkg.DefaultTabularViewCells:
			largeStored++
		default:
			ordinary = append(ordinary, token)
		}
	}
	if largeStored+largeIncoming > maxLargeSnapshots {
		return nil, errLargeTabularStoreFull
	}

	// Preserve the ordinary pool's oldest-first eviction for successful runs.
	if evict := len(ordinary) + ordinaryIncoming - maxOrdinarySnapshots; evict > 0 {
		sort.Slice(ordinary, func(i, j int) bool {
			return store.items[ordinary[i]].expires.Before(store.items[ordinary[j]].expires)
		})
		for _, token := range ordinary[:evict] {
			delete(store.items, token)
		}
	}
	for _, token := range expired {
		delete(store.items, token)
	}
	if store.items == nil {
		store.items = make(map[string]*tabularResult, len(snapshots))
	}
	tokens := make([]string, len(snapshots))
	for i, snapshot := range snapshots {
		token := uuid.NewString()
		snapshot.expires = now.Add(tabularResultLifetime)
		store.items[token] = snapshot
		tokens[i] = token
	}
	return tokens, nil
}

// Correlate form publication, view and export without logging the result URI,
// session, report data or user permissions.
func tabularLookupLog(r *http.Request, token, reason string) {
	sum := sha256.Sum256([]byte(token))
	uiLog().DebugContext(r.Context(), "tabular result", "result_id", fmt.Sprintf("%x", sum[:8]),
		"format", chi.URLParam(r, "format"), "reason", reason)
}

func (s *Server) readableTabular(r *http.Request, token string) (*tabularResult, bool) {
	owner, err := tabularOwner(r)
	if err != nil {
		tabularLookupLog(r, token, "invalid_session")
		return nil, false
	}
	store := &s.tabularResults
	store.mu.Lock()
	v := store.items[token]
	if v == nil {
		v = store.workbooks[token]
	}
	store.mu.Unlock()
	var reason string
	switch {
	case v == nil:
		reason = "missing"
	case time.Now().After(v.expires):
		reason = "expired"
	case v.owner != owner:
		reason = "owner_changed"
	case v.generation != s.reg.Generation():
		reason = "configuration_changed"
	}
	if reason != "" {
		tabularLookupLog(r, token, reason)
		return nil, false
	}
	scope := v.scope
	switch scope.Kind {
	case "report":
		rep := s.reg.GetReport(scope.Name)
		if rep == nil || !s.can(r, "report", scope.Name, "run") {
			tabularLookupLog(r, token, "access_denied")
			return nil, false
		}
		r = r.WithContext(reportMandatoryReadContext(r.Context(), rep))
	case "processor":
		p := s.reg.GetProcessor(scope.Name)
		if p == nil || !s.can(r, "processor", scope.Name, "run") || !s.canRunExternalProc(r, p) {
			tabularLookupLog(r, token, "access_denied")
			return nil, false
		}
	default:
		e := s.reg.GetEntity(scope.Name)
		if e == nil || !s.can(r, string(e.Kind), e.Name, "read") {
			tabularLookupLog(r, token, "access_denied")
			return nil, false
		}
		if scope.ID != "" {
			id, err := uuid.Parse(scope.ID)
			if err != nil || !s.rowAllowsID(r.Context(), e, "read", id) {
				tabularLookupLog(r, token, "access_denied")
				return nil, false
			}
		}
	}
	if scope.Kind == "report" || scope.Kind == "processor" {
		snapshot, err := access.MandatoryRowSnapshot(r.Context(), auth.UserFromContext(r.Context()), s.reg, s.store)
		if err != nil || snapshot != scope.MandatoryRowSnapshot {
			tabularLookupLog(r, token, "row_scope_changed")
			return nil, false
		}
	}
	return v, true
}

func (s *Server) tabularView(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	v, ok := s.readableTabular(r, token)
	if !ok {
		http.Error(w, "not found", 404)
		return
	}
	tabularLookupLog(r, token, "authorized")
	w.Header().Set("Cache-Control", "private, no-store")
	if v.workbook != nil {
		if chi.URLParam(r, "format") != "xlsx" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": v.workbook.name}))
		writeDownload(w, v.workbook.name, v.workbook.data)
		return
	}
	base := "/ui/tabular/" + url.PathEscape(token)
	switch chi.URLParam(r, "format") {
	case "xlsx", "pdf", "print":
		_, finish, allowed := s.beginOperation(r, opReportExport, v.scope.Name)
		if !allowed {
			http.Error(w, "export limit", http.StatusTooManyRequests)
			return
		}
		defer finish("ok", 0, false)
		var data []byte
		var err error
		ext := chi.URLParam(r, "format")
		printPreview := ext == "print"
		if printPreview {
			ext = "pdf"
		}
		if ext == "xlsx" {
			data, err = v.doc.XLSX()
			w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		} else {
			data, err = v.doc.PDF(sheet.PDFOptions{})
			w.Header().Set("Content-Type", "application/pdf")
		}
		if err != nil {
			http.Error(w, "export failed", 500)
			return
		}
		name := v.doc.FileName
		if name == "" {
			name = v.scope.Name
		}
		name = strings.Map(func(c rune) rune {
			if c < ' ' || strings.ContainsRune("/\\\";", c) {
				return '_'
			}
			return c
		}, name)
		disposition := "attachment"
		if printPreview {
			disposition = "inline"
		}
		w.Header().Set("Content-Disposition", disposition+"; filename*=UTF-8''"+url.PathEscape(strings.TrimSuffix(name, "."+ext)+"."+ext))
		_, _ = w.Write(data)
	case "cell":
		row, e1 := strconv.Atoi(r.URL.Query().Get("row"))
		col, e2 := strconv.Atoi(r.URL.Query().Get("col"))
		if e1 != nil || e2 != nil {
			http.NotFound(w, r)
			return
		}
		c := v.doc.GetCell(row, col)
		if c == nil || c.Drilldown == nil {
			http.NotFound(w, r)
			return
		}
		target := s.reg.GetEntity(c.Drilldown.Entity)
		id, err := uuid.Parse(c.Drilldown.ID)
		if target == nil || err != nil || !s.can(r, string(target.Kind), target.Name, "read") || !s.rowAllowsID(r.Context(), target, "read", id) {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/ui/"+string(target.Kind)+"/"+url.PathEscape(target.Name)+"/"+id.String(), http.StatusSeeOther)
	default:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if chi.URLParam(r, "format") != "" {
			http.NotFound(w, r)
			return
		}
		printURL := ""
		if v.doc.AutoScale {
			printURL = base + "/print"
		}
		title := ""
		flow := !s.legacyEntityUI(r)
		if flow {
			lang := s.resolveLang(r)
			switch v.scope.Kind {
			case "report":
				if rep := s.reg.GetReport(v.scope.Name); rep != nil {
					title = rep.DisplayName(lang)
				}
			case "processor":
				if proc := s.reg.GetProcessor(v.scope.Name); proc != nil {
					title = proc.DisplayName(lang)
				}
			}
		}
		if flow && title != "" && v.scope.Period != "" {
			title += " — " + v.scope.Period
		}
		rows := ""
		if flow && v.scope.ReportRows != nil {
			rows = s.resultRowCountLabel(r, *v.scope.ReportRows)
		}
		embeddedReport := v.scope.Kind == "report" && r.URL.Query().Get("embedded") == "1"
		fillViewport := false
		if embeddedReport {
			rep := s.reg.GetReport(v.scope.Name)
			fillViewport = rep != nil && rep.FormInlineSheets
		}
		_, _ = w.Write([]byte(v.doc.HTML(sheet.HTMLOptions{
			Title: title, RowCountLabel: rows, CellTextFlow: flow,
			DoubleClickReferences: flow && (v.scope.Kind == "report" || v.scope.Kind == "processor"),
			PDFURL:                base + "/pdf", PrintURL: printURL, XLSXURL: base + "/xlsx",
			Embedded: v.scope.Form != "" || embeddedReport, FillViewport: fillViewport,
			PlainRows: v.scope.PlainRows, Compact: v.scope.Compact,
			CompactToolbar:  flow && v.scope.Kind == "report" && s.cfg.reportUIAllowed(r),
			ParentDrilldown: v.scope.CustomDrilldown,
			DrilldownURL: func(row, col int) string {
				return base + "/cell?row=" + strconv.Itoa(row) + "&col=" + strconv.Itoa(col)
			},
		})))
	}
}

func sanitizeTabularCell(c *sheet.Cell) {
	c.RichHTML = richtext.Sanitize(c.RichHTML)
	// A result never fetches arbitrary remote images during viewing or export.
	if !strings.HasPrefix(c.Picture, "data:image/") {
		c.Picture = ""
	}
	switch c.Align {
	case "", "left", "center", "right", "justify":
	default:
		c.Align = "left"
	}
	switch c.Vertical {
	case "", "top", "center", "middle", "bottom":
	default:
		c.Vertical = "top"
	}
}

type tabularLayouts struct {
	s     *Server
	owner string
}

func (t *tabularLayouts) CallMethod(name string, args []any) any {
	if !strings.EqualFold(name, "Получить") && !strings.EqualFold(name, "Get") {
		return nil
	}
	if len(args) != 1 {
		interpreter.RaiseUserError("ПолучитьМакет: требуется имя")
	}
	wanted := fmt.Sprint(args[0])
	for _, layout := range t.s.reg.GetLayoutForms(t.owner) {
		if strings.EqualFold(layout.Name, wanted) {
			return interpreter.NewMaket(layout.Layout)
		}
	}
	interpreter.RaiseUserError("макет не найден")
	return nil
}

func (s *Server) attachTabularResults(w http.ResponseWriter, r *http.Request, scope tabularScope, f *formObjectThis, resp *formEventResponse) {
	if len(f.tabular) == 0 {
		return
	}
	resp.TabularDocuments = make(map[string]string, len(f.tabular))
	for name, doc := range f.tabular {
		fieldScope := scope
		if scope.Kind != "processor" && f.obj != nil && f.obj.ID != uuid.Nil {
			fieldScope.ID = f.obj.ID.String()
		}
		fieldScope.Field = name
		f.form.Walk(func(el *metadata.FormElement) bool {
			if el != nil && el.Kind == metadata.FormElementSpreadsheet && strings.EqualFold(formDataPathFieldName(el.DataPath), name) {
				fieldScope.CustomDrilldown = fieldScope.CustomDrilldown || el.Handlers[metadata.FormEventDrilldown] != ""
				fieldScope.PlainRows = fieldScope.PlainRows || el.TabularPlainRows
				fieldScope.Compact = fieldScope.Compact || el.TabularCompact
				if el.TabularResultTab {
					fieldScope.Period = displayedReportPeriod(f.Get(el.TabularPeriodFrom), f.Get(el.TabularPeriodTo))
				}
			}
			return true
		})
		var model *sheet.Document
		if doc != nil {
			model = doc.Doc
		}
		path, err := s.publishTabular(w, r, fieldScope, model)
		if err != nil {
			resp.OK = false
			resp.Error = "не удалось открыть табличный документ"
			resp.TabularDocuments = nil
			return
		}
		resp.TabularDocuments[name] = path
	}
}

// A processor can publish an XLSX or a form-only spreadsheet. Bind those
// results to the scope captured before executing their form handler.
func (s *Server) processorTabularSnapshot(ctx context.Context, form *metadata.FormModule, entity *metadata.Entity, outputElement *metadata.FormElement) ([32]byte, error) {
	if outputElement != nil && outputElement.WorkbookSave {
		return access.MandatoryRowSnapshot(ctx, auth.UserFromContext(ctx), s.reg, s.store)
	}
	for _, attr := range form.Attributes {
		if attr != nil && tabularAttribute(form, entity, attr.Name) {
			return access.MandatoryRowSnapshot(ctx, auth.UserFromContext(ctx), s.reg, s.store)
		}
	}
	return [32]byte{}, nil
}

func tabularAttribute(form *metadata.FormModule, entity *metadata.Entity, name string) bool {
	if form == nil {
		return false
	}
	for _, a := range form.Attributes {
		if a != nil && strings.EqualFold(a.Name, name) && !a.Save && (strings.EqualFold(a.TypeRef, "ТабличныйДокумент") || strings.EqualFold(a.TypeRef, "SpreadsheetDocument")) {
			_, exists := entityFieldByName(entity, name)
			return !exists
		}
	}
	return false
}

type reportDSLQueryReadsKey struct{}
type reportDSLQueryReads struct {
	allowed               map[string]bool
	withoutMandatoryScope map[string]bool
}

func (s *Server) captureReportScope(ctx context.Context) (context.Context, [32]byte, error) {
	ctx = access.WithUserCardSnapshot(ctx, s.store)
	snapshot, err := access.MandatoryRowSnapshot(ctx, auth.UserFromContext(ctx), s.reg, s.store)
	return ctx, snapshot, err
}

func reportMandatoryReadContext(ctx context.Context, rep *reportpkg.Report) context.Context {
	if rep.External {
		ctx = access.WithMandatoryReadEnforcement(ctx, nil)
		return access.WithMandatoryReadException(ctx, nil)
	}
	ctx = access.WithMandatoryReadEnforcement(ctx, rep.MandatoryReadEnforceRoles)
	return access.WithMandatoryReadException(ctx, rep.MandatoryReadExceptRoles)
}

func reportDSLQueryContext(ctx context.Context, rep *reportpkg.Report) context.Context {
	var reads reportDSLQueryReads
	user := auth.UserFromContext(ctx)
	if !rep.External && len(rep.SourceRead) > 0 && user != nil && !user.IsAdmin && user.Has("report", rep.Name, "run") {
		reads.allowed = make(map[string]bool)
		reads.withoutMandatoryScope = make(map[string]bool)
		for role, sources := range rep.SourceRead {
			if !user.HasAnyRole([]string{role}) {
				continue
			}
			grantedByRole := make(map[string]bool, len(sources))
			for _, source := range sources {
				key := strings.ToLower(strings.TrimSpace(source))
				grantedByRole[key] = true
				reads.allowed[key] = true
			}
			for _, source := range rep.SourceReadWithoutMandatoryScope[role] {
				key := strings.ToLower(strings.TrimSpace(source))
				if grantedByRole[key] {
					reads.withoutMandatoryScope[key] = true
				}
			}
		}
	}
	if len(reads.allowed) == 0 && ctx.Value(reportDSLQueryReadsKey{}) == nil {
		return ctx
	}
	return context.WithValue(ctx, reportDSLQueryReadsKey{}, reads)
}

type tabularReportDocument struct {
	document *sheet.Document
	book     *interpreter.SpreadsheetWorkbook
}

func (s *Server) buildTabularReportDocument(r *http.Request, rep *reportpkg.Report, params map[string]any, rows []map[string]any) (tabularReportDocument, error) {
	result, err := s.executeReportResult(r, rep, rep.ResultProc, params, rows)
	if err != nil {
		return tabularReportDocument{}, err
	}
	switch v := result.(type) {
	case *interpreter.SpreadsheetDocument:
		if v != nil && v.Doc != nil {
			v.Doc.GroupReportNumbers()
			return tabularReportDocument{document: v.Doc}, nil
		}
	case *interpreter.SpreadsheetWorkbook:
		if v != nil && !rep.External {
			v.GroupReportNumbers()
			return tabularReportDocument{book: v}, nil
		}
	}
	return tabularReportDocument{}, fmt.Errorf("процедура должна возвращать ТабличныйДокумент или книгу")
}

// reportDateText formats an instant in the report's calendar, independently of
// the process and database time zones.
func reportDateText(location *time.Location) interpreter.BuiltinFunc {
	return func(args []any, _ string, _ int) (any, error) {
		if len(args) != 1 {
			return nil, errors.New("ДатаОтчетаСтрокой: ожидается одна дата")
		}
		var stamp time.Time
		switch value := args[0].(type) {
		case nil:
			return "", nil
		case time.Time:
			stamp = value
		case string:
			if value == "" {
				return "", nil
			}
			var valid bool
			if stamp, valid = storage.ParseRegPeriod(value); !valid {
				return nil, errors.New("ДатаОтчетаСтрокой: некорректная дата")
			}
		default:
			return nil, errors.New("ДатаОтчетаСтрокой: некорректная дата")
		}
		if stamp.IsZero() || stamp.Year() <= 1 {
			return "", nil
		}
		return format1c.DateTime(stamp.In(location)), nil
	}
}

func (s *Server) executeReportResult(r *http.Request, rep *reportpkg.Report, procedure string, params map[string]any, rows []map[string]any) (any, error) {
	if _, filtered := r.Context().Value(reportSourceFilterKey{}).(*reportSourceFilterState); filtered {
		// Filtered SQL inputs do not prove the returned document's lineage.
		// Until a host-sealed producer trace is available, stop before creating
		// any DSL capabilities or executing the module, including caught errors.
		return nil, errReportFilterProducerUnproven
	}
	decl := s.reg.GetProcedure(rep.Name, procedure)
	if decl == nil {
		return nil, fmt.Errorf("процедура результата отчёта не найдена")
	}
	ctx := reportDSLQueryContext(r.Context(), rep)
	ctx = resultDisplayContext(ctx, rep, procedure, params)
	vars, tx := s.buildDSLVarsTx(ctx, runtime.NewMovementsCollector("report", uuid.Nil))
	defer rollbackDSLExecution(tx)
	if !rep.External {
		s.bindPhoneComparison(vars, tx.Ctx, rep.ComparePhoneField)
		vars["ОтказатьВДоступеКОтчету"] = interpreter.BuiltinFunc(refuseReportAccess)
	}
	for name, fn := range interpreter.NewSpreadsheetFunctions() {
		vars[name] = fn
	}
	vars["ДатаОтчетаСтрокой"] = reportDateText(rep.CalendarLocation())
	vars["Параметры"] = &interpreter.MapThis{M: params}
	resultRows := &interpreter.Array{}
	for _, row := range rows {
		resultRows.CallMethod("добавить", []any{interpreter.NewStructFromMap(row)})
	}
	vars["Результат"] = resultRows
	installTabularLayouts(vars, &tabularLayouts{s: s, owner: rep.Name})
	var result any
	profile := interpreter.SandboxProfile{Context: ctx, MaxWallClock: 30 * time.Second}
	err := s.interp.RunSandboxed(decl, &interpreter.MapThis{M: params}, profile, &result, vars)
	if err = finishDSLExecution(tx, err); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Server) runTabularReport(w http.ResponseWriter, r *http.Request, rep *reportpkg.Report, params map[string]any, rows []map[string]any, snapshot [32]byte, page map[string]any) error {
	output, err := s.buildTabularReportDocument(r, rep, params, rows)
	if err != nil {
		return err
	}
	sheets := []sheet.WorkbookSheet{{Document: output.document}}
	if output.book != nil {
		sheets = output.book.Sheets()
		if len(sheets) == 0 || len(sheets) > 8 {
			return fmt.Errorf("в отчётной книге должно быть от одного до восьми листов")
		}
	}
	type resultLink struct{ Name, URL string }
	snapshots := make([]*tabularResult, 0, len(sheets))
	period := reportPeriodCaption(rep, params)
	for _, sh := range sheets {
		count := sh.Document.ReportRows
		if count == nil {
			inputRows := len(rows)
			count = &inputRows
		}
		scope := tabularScope{Kind: "report", Name: rep.Name, Period: period, ReportRows: count, MandatoryRowSnapshot: snapshot}
		prepared, err := s.prepareTabularSnapshot(scope, sh.Document)
		if err != nil {
			return err
		}
		snapshots = append(snapshots, prepared)
	}
	paths, err := s.publishTabularSnapshots(w, r, snapshots)
	if err != nil {
		return err
	}
	links := make([]resultLink, len(sheets))
	for i, sh := range sheets {
		links[i] = resultLink{sh.Name, paths[i]}
	}
	if page == nil && len(links) == 1 {
		path := links[0].URL
		if r.URL.Query().Get("__ob_embed_result") == "1" {
			path += "?embedded=1"
		}
		http.Redirect(w, r, path, http.StatusSeeOther)
		return nil
	}
	if page == nil {
		page = map[string]any{"Report": rep, "ReportResultOnly": true, "ReportResultTitle": rep.DisplayName(s.resolveLang(r))}
	}
	page["TabularReportURL"] = links[0].URL + "?embedded=1"
	if len(links) > 1 {
		page["TabularReportLinks"] = links
	}
	s.render(w, r, "page-report", page)
	return nil
}
