package ui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
)

// «Настройка списка» документов и справочников за пользователем: какие
// колонки показывать, в каком порядке и какой ширины. Дополнительные поля
// добавляются в настройку по требованию. Хранение — _settings, как у журналов.

const maxListSettingsBytes = 32 * 1024

var errListSettingsTooLarge = errors.New("настройка списка слишком велика")

type ListUserSettings struct {
	Columns []ListColumnSetting `json:"columns,omitempty"`
}

type ListColumnSetting struct {
	Field   string `json:"field"`
	Visible bool   `json:"visible"`
	// Width — ширина колонки в px; 0 — по содержимому.
	Width int `json:"width,omitempty"`
}

// listColumnUI — колонка для окна настройки и для отрисовки списка.
type listColumnUI struct {
	Field   metadata.Field
	Visible bool
	Width   int
	Extra   bool
}

const (
	listColumnMinWidth = 40
	listColumnMaxWidth = 1200
)

func parseListSettings(raw string) (*ListUserSettings, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var st ListUserSettings
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// listSettingsColumns — все колонки списка в порядке пользователя (известные
// настройке — первыми, в её порядке; новые реквизиты — в конце, видимыми).
// Поля, которых больше нет, отбрасываются.
func listSettingsColumns(entity *metadata.Entity, st *ListUserSettings) []listColumnUI {
	return mergeListSettingsColumns(resolveListColumns(entity), nil, st, nil)
}

func mergeListSettingsColumns(base []metadata.Field, extra map[string]metadata.Field, st *ListUserSettings, locked map[string]bool) []listColumnUI {
	byName := make(map[string]listColumnUI, len(base)+len(extra))
	for _, f := range base {
		byName[strings.ToLower(f.Name)] = listColumnUI{Field: f, Visible: true}
	}
	for key, f := range extra {
		byName[key] = listColumnUI{Field: f, Extra: true}
	}
	out := make([]listColumnUI, 0, len(base))
	seen := map[string]bool{}
	if st != nil {
		for _, c := range st.Columns {
			key := strings.ToLower(strings.TrimSpace(c.Field))
			col, ok := byName[key]
			if !ok || seen[key] || locked[key] {
				continue
			}
			seen[key] = true
			w := c.Width
			if w != 0 && w < listColumnMinWidth {
				w = listColumnMinWidth
			}
			if w > listColumnMaxWidth {
				w = listColumnMaxWidth
			}
			col.Visible, col.Width = c.Visible, w
			out = append(out, col)
		}
	}
	for _, f := range base {
		if !seen[strings.ToLower(f.Name)] {
			out = append(out, listColumnUI{Field: f, Visible: true})
		}
	}
	// Совсем пустой список колонок бесполезен — тогда показываем первую.
	any := false
	for _, c := range out {
		any = any || c.Visible
	}
	if !any && len(out) > 0 {
		out[0].Visible = true
	}
	return out
}

// listColumnPolicy is shared by the picker, saved preferences and the render path.
// Explicit form columns can be fixed in the layout even when excluded from personal settings.
func (s *Server) listColumnPolicy(ctx context.Context, e *metadata.Entity) map[string]bool {
	excluded := make(map[string]bool, len(e.ListColumnExclude))
	for _, name := range e.ListColumnExclude {
		excluded[strings.ToLower(name)] = true
	}
	decisions := s.fieldDecisions(ctx, e)
	for _, f := range e.Fields {
		if f.ListHidden || access.ListRoleHidden(auth.UserFromContext(ctx), f) || f.PII || f.ReportPII || f.Type == metadata.FieldTypeImage || decisions[f.Name].Masked() {
			excluded[strings.ToLower(f.Name)] = true
		}
	}
	if e.Activity != nil && len(e.ListFilters) > 0 {
		excluded[strings.ToLower(e.Activity.Field)] = true
	}
	return excluded
}

func (s *Server) extraListColumnAllowed(r *http.Request, f metadata.Field) bool {
	if f.RefEntity == "" {
		return true
	}
	target := s.reg.GetEntity(f.RefEntity)
	if target == nil || !s.can(r, string(target.Kind), target.Name, "read") {
		return false
	}
	for _, label := range displayField(target) {
		if label.PII || label.ReportPII {
			return false
		}
	}
	return true
}

func (s *Server) listColumnsForRequest(r *http.Request, e *metadata.Entity, st *ListUserSettings) ([]listColumnUI, map[string]bool) {
	base := resolveListColumns(e)
	excluded := s.listColumnPolicy(r.Context(), e)
	if st == nil || s.uiConfigForRequest(r).DisableExtraListColumns {
		return mergeListSettingsColumns(base, nil, st, excluded), excluded
	}
	baseFields := make(map[string]bool, len(base))
	for _, f := range base {
		baseFields[strings.ToLower(f.Name)] = true
	}
	extra := make(map[string]metadata.Field)
	for _, c := range st.Columns {
		key := strings.ToLower(strings.TrimSpace(c.Field))
		if baseFields[key] || excluded[key] {
			continue
		}
		if f := uiFieldByNameFold(e, key); f != nil && s.extraListColumnAllowed(r, *f) {
			extra[key] = *f
		}
	}
	return mergeListSettingsColumns(base, extra, st, excluded), excluded
}

func visibleListColumns(cols []listColumnUI) []listColumnUI {
	out := make([]listColumnUI, 0, len(cols))
	for _, c := range cols {
		if c.Visible {
			out = append(out, c)
		}
	}
	return out
}

// canonicalListSettingsJSON — настройка, приведённая к колонкам списка.
func canonicalListSettingsJSON(cols []listColumnUI, excluded map[string]bool) string {
	canon := ListUserSettings{Columns: make([]ListColumnSetting, 0, len(cols))}
	for _, c := range cols {
		if excluded[strings.ToLower(c.Field.Name)] {
			continue
		}
		canon.Columns = append(canon.Columns, ListColumnSetting{Field: c.Field.Name, Visible: c.Visible, Width: c.Width})
	}
	b, _ := json.Marshal(canon)
	return string(b)
}

func (s *Server) loadListSettings(r *http.Request, entity *metadata.Entity) *ListUserSettings {
	if s.store == nil || entity == nil {
		return nil
	}
	raw, err := s.store.GetListUserSettings(r.Context(), string(entity.Kind), entity.Name, currentUserLogin(r))
	if err != nil || raw == "" {
		return nil
	}
	st, err := parseListSettings(raw)
	if err != nil {
		return nil
	}
	return st
}

// listSettingsData — данные шаблона списка: колонки к показу и окно настройки.
func (s *Server) listSettingsData(entity *metadata.Entity, data map[string]any, cols []listColumnUI, excluded map[string]bool, active bool) {
	data["ListColumns"] = visibleListColumns(cols)
	if form := pickManagedForm(entity, "list"); form != nil {
		data["ListWrapColumns"] = form.ListWrapColumns
	}
	settings := make([]listColumnUI, 0, len(cols))
	for _, col := range cols {
		if !excluded[strings.ToLower(col.Field.Name)] {
			settings = append(settings, col)
		}
	}
	data["ListSettingsColumns"] = settings
	data["ListSettingsJSON"] = canonicalListSettingsJSON(settings, nil)
	data["ListSettingsActive"] = active
	data["ListSettingsURL"] = "/ui/" + strings.ToLower(string(entity.Kind)) + "/" + url.PathEscape(strings.ToLower(entity.Name)) + "/list-settings"
}

func (s *Server) listSettingsFields(w http.ResponseWriter, r *http.Request) {
	e := s.getEntity(w, r)
	e = listFieldView(r.Context(), e)
	if e == nil || !s.requirePerm(w, r, string(e.Kind), e.Name, "read") {
		return
	}
	excluded := s.listColumnPolicy(r.Context(), e)
	for _, f := range resolveListColumns(e) {
		excluded[strings.ToLower(f.Name)] = true
	}
	type option struct {
		Name  string `json:"name"`
		Label string `json:"label"`
	}
	fields := make([]option, 0)
	if !s.uiConfigForRequest(r).DisableExtraListColumns {
		lang := s.resolveLang(r)
		for _, f := range e.Fields {
			if !excluded[strings.ToLower(f.Name)] && s.extraListColumnAllowed(r, f) {
				fields = append(fields, option{Name: f.Name, Label: f.DisplayName(lang)})
			}
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	_ = json.NewEncoder(w).Encode(fields)
}

func listReturnURL(r *http.Request, entity *metadata.Entity) string {
	fallback := "/ui/" + strings.ToLower(string(entity.Kind)) + "/" + url.PathEscape(strings.ToLower(entity.Name))
	raw := strings.TrimSpace(r.FormValue("__return"))
	if raw == "" {
		return fallback
	}
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(u.Path, "/ui/") {
		return fallback
	}
	return u.RequestURI()
}

// listSettingsSave сохраняет настройку. Запрос fetch (перетаскивание ширины)
// получает 204, обычная форма — переход обратно к списку.
func (s *Server) listSettingsSave(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, defaultFormMemoryBytes)
	entity := s.getEntity(w, r)
	entity = listFieldView(r.Context(), entity)
	if entity == nil {
		return
	}
	if !s.requirePerm(w, r, string(entity.Kind), entity.Name, "read") {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, s.errText(r, err), http.StatusBadRequest)
		return
	}
	raw := r.FormValue("__list_settings")
	if len(raw) > maxListSettingsBytes {
		http.Error(w, s.errText(r, errListSettingsTooLarge), http.StatusRequestEntityTooLarge)
		return
	}
	st, err := parseListSettings(raw)
	if err != nil {
		http.Error(w, s.errText(r, err), http.StatusBadRequest)
		return
	}
	cols, excluded := s.listColumnsForRequest(r, entity, st)
	if err := s.store.SaveListUserSettings(r.Context(), string(entity.Kind), entity.Name, currentUserLogin(r), canonicalListSettingsJSON(cols, excluded)); err != nil {
		s.serverError(w, r, err)
		return
	}
	if r.Header.Get("X-Requested-With") == "obListSettings" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, listReturnURL(r, entity), http.StatusSeeOther)
}

func (s *Server) listSettingsReset(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, defaultFormMemoryBytes)
	entity := s.getEntity(w, r)
	if entity == nil {
		return
	}
	if !s.requirePerm(w, r, string(entity.Kind), entity.Name, "read") {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, s.errText(r, err), http.StatusBadRequest)
		return
	}
	if err := s.store.DeleteListUserSettings(r.Context(), string(entity.Kind), entity.Name, currentUserLogin(r)); err != nil {
		s.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, listReturnURL(r, entity), http.StatusSeeOther)
}

// listColumnFields — реквизиты колонок (для шаблона: дерево и строки списка).
func listColumnFields(cols []listColumnUI) []metadata.Field {
	out := make([]metadata.Field, 0, len(cols))
	for _, c := range cols {
		out = append(out, c.Field)
	}
	return out
}

// listDefaultColumnWidth — ширина колонки без заданной, когда у других она
// задана и таблица раскладывается фиксированно.
const listDefaultColumnWidth = 150

// listColumnsFixed — у какой-то показанной колонки задана ширина: таблица
// раскладывается фиксированно, иначе ширины — по содержимому, как раньше.
func listColumnsFixed(cols []listColumnUI) bool {
	for _, c := range cols {
		if c.Width > 0 {
			return true
		}
	}
	return false
}

func listColumnWidth(c listColumnUI) int {
	if c.Width > 0 {
		return c.Width
	}
	return listDefaultColumnWidth
}

// listTableWidth — ширина таблицы при фиксированной раскладке: сумма колонок
// и служебных (✓ документа, «Группа» поиска, кнопка «Открыть»).
func listTableWidth(cols []listColumnUI, document, group, rowActions bool) int {
	w := 0
	if rowActions {
		w += 90
	}
	if document {
		w += 36
	}
	if group {
		w += 160
	}
	for _, c := range cols {
		w += listColumnWidth(c)
	}
	return w
}
