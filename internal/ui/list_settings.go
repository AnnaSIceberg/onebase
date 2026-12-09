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
// выбираются из метаданных объекта и не показываются по умолчанию.
// Хранение — _settings, как у журналов.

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
	Field      metadata.Field
	Visible    bool
	Width      int
	Additional bool
}

type listColumnOptions struct {
	defaults   []metadata.Field
	editable   map[string]listColumnUI
	locked     map[string]listColumnUI
	additional []metadata.Field
}

// listSettingsFieldExcluded applies regardless of the role or its PII privileges.
func (s *Server) listSettingsFieldExcluded(entity string, f metadata.Field) bool {
	if f.ListHidden || f.PII || f.ReportPII || strings.HasPrefix(f.Name, "_") {
		return true
	}
	switch strings.ToLower(f.Name) {
	case "id", "uuid", "guid", "version", "parent_id", "is_folder", "posted",
		"deletion_mark", "created_at", "updated_at", "deleted_at", "recorder", "recorder_type", "line_number":
		return true
	}
	for _, scope := range []string{"*", entity} {
		for _, name := range s.cfg.ListSettingsExcludedFields[scope] {
			if strings.EqualFold(name, f.Name) {
				return true
			}
		}
	}
	return false
}

func (s *Server) listSettingsOptions(ctx context.Context, entity *metadata.Entity, st *ListUserSettings, all bool) listColumnOptions {
	options := listColumnOptions{defaults: resolveListColumns(entity), editable: make(map[string]listColumnUI)}
	masked := access.FieldDecisions(auth.UserFromContext(ctx), string(entity.Kind), entity.Name, entity)
	defined := make(map[string]bool, len(options.defaults))
	options.locked = make(map[string]listColumnUI)
	for _, f := range options.defaults {
		name := strings.ToLower(f.Name)
		defined[name] = true
		if !s.listSettingsFieldExcluded(entity.Name, f) && !masked[f.Name].Masked() {
			options.editable[name] = listColumnUI{Field: f}
		} else {
			options.locked[name] = listColumnUI{Field: f}
		}
	}
	if !all && (st == nil || len(st.Columns) == 0) {
		return options
	}
	requested := make(map[string]bool)
	if st != nil {
		for _, col := range st.Columns {
			requested[strings.ToLower(strings.TrimSpace(col.Field))] = true
		}
	}
	refAllowed := make(map[string]bool)
	for _, f := range listVisibleFields(entity.Fields) {
		name := strings.ToLower(f.Name)
		if defined[name] || (!all && !requested[name]) || s.listSettingsFieldExcluded(entity.Name, f) || masked[f.Name].Masked() {
			continue
		}
		if f.RefEntity != "" {
			allowed, known := refAllowed[f.RefEntity]
			if !known {
				allowed = s.listSettingsReadableReference(ctx, f.RefEntity)
				refAllowed[f.RefEntity] = allowed
			}
			if !allowed {
				continue
			}
		}
		options.editable[name] = listColumnUI{Field: f, Additional: true}
		options.additional = append(options.additional, f)
	}
	return options
}

func (s *Server) listSettingsReadableReference(ctx context.Context, name string) bool {
	target := s.reg.GetEntity(name)
	if target == nil || !s.canCtx(ctx, string(target.Kind), target.Name, "read") {
		return false
	}
	masked := access.FieldDecisions(auth.UserFromContext(ctx), string(target.Kind), target.Name, target)
	labels := displayField(target)
	for _, f := range labels {
		if s.listSettingsFieldExcluded(target.Name, f) || masked[f.Name].Masked() {
			return false
		}
	}
	return len(labels) > 0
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
	base := resolveListColumns(entity)
	options := listColumnOptions{defaults: base, editable: make(map[string]listColumnUI, len(base))}
	for _, f := range base {
		options.editable[strings.ToLower(f.Name)] = listColumnUI{Field: f}
	}
	return options.columns(st)
}

func (options listColumnOptions) columns(st *ListUserSettings) []listColumnUI {
	out := make([]listColumnUI, 0, len(options.defaults))
	seen := map[string]bool{}
	if st != nil {
		for _, c := range st.Columns {
			key := strings.ToLower(strings.TrimSpace(c.Field))
			col, ok := options.editable[key]
			if !ok {
				col, ok = options.locked[key]
			}
			if !ok || seen[key] {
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
	for _, f := range options.defaults {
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
func (options listColumnOptions) settingsJSON(cols []listColumnUI, previous *ListUserSettings) string {
	canon := ListUserSettings{Columns: make([]ListColumnSetting, 0, len(cols))}
	for _, c := range cols {
		if _, ok := options.editable[strings.ToLower(c.Field.Name)]; ok {
			canon.Columns = append(canon.Columns, ListColumnSetting{Field: c.Field.Name, Visible: c.Visible, Width: c.Width})
		}
	}
	if previous != nil {
		for _, col := range previous.Columns {
			if _, locked := options.locked[strings.ToLower(strings.TrimSpace(col.Field))]; locked {
				canon.Columns = append(canon.Columns, col)
			}
		}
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
func (s *Server) listSettingsData(entity *metadata.Entity, options listColumnOptions, cols []listColumnUI, active bool, data map[string]any) {
	data["ListColumns"] = visibleListColumns(cols)
	if form := pickManagedForm(entity, "list"); form != nil {
		data["ListWrapColumns"] = form.ListWrapColumns
	}
	configured := make([]listColumnUI, 0, len(cols))
	for _, col := range cols {
		key := strings.ToLower(col.Field.Name)
		if _, ok := options.editable[key]; ok {
			configured = append(configured, col)
		}
	}
	data["ListSettingsColumns"] = configured
	data["ListSettingsJSON"] = options.settingsJSON(cols, nil)
	data["ListSettingsActive"] = active
	data["ListSettingsURL"] = "/ui/" + strings.ToLower(string(entity.Kind)) + "/" + url.PathEscape(strings.ToLower(entity.Name)) + "/list-settings"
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

func (s *Server) listSettingsFields(w http.ResponseWriter, r *http.Request) {
	entity := s.getEntity(w, r)
	if entity == nil || !s.requirePerm(w, r, string(entity.Kind), entity.Name, "read") {
		return
	}
	options := s.listSettingsOptions(r.Context(), entity, nil, true)
	fields := make([]EnumOption, 0, len(options.additional))
	lang := s.resolveLang(r)
	for _, f := range options.additional {
		fields = append(fields, EnumOption{Value: f.Name, Label: f.DisplayName(lang)})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	_ = json.NewEncoder(w).Encode(fields)
}

// listSettingsSave сохраняет настройку. Запрос fetch (перетаскивание ширины)
// получает 204, обычная форма — переход обратно к списку.
func (s *Server) listSettingsSave(w http.ResponseWriter, r *http.Request) {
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
	options := s.listSettingsOptions(r.Context(), entity, st, false)
	previous := s.loadListSettings(r, entity)
	if err := s.store.SaveListUserSettings(r.Context(), string(entity.Kind), entity.Name, currentUserLogin(r), options.settingsJSON(options.columns(st), previous)); err != nil {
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

func additionalListReferences(cols []listColumnUI) map[string]bool {
	var refs map[string]bool
	for _, col := range cols {
		if col.Visible && col.Additional && col.Field.RefEntity != "" {
			if refs == nil {
				refs = make(map[string]bool)
			}
			refs[col.Field.Name] = true
		}
	}
	return refs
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
