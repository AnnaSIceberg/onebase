package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

type personalField struct {
	Name, Label, Type string
	Hierarchy         bool
	Selected          bool
	Condition         storage.UserComparison
	Labels            []string
}
type personalPanel struct {
	Fields   []*personalField
	Selected []*personalField
}

func (s *Server) listColumnPolicy(ctx context.Context, e *metadata.Entity) map[string]bool {
	excluded := make(map[string]bool)
	decisions := s.fieldDecisions(ctx, e)
	for _, f := range e.Fields {
		if f.ListHidden || f.PII || f.ReportPII || f.Type == metadata.FieldTypeImage || decisions[f.Name].Masked() {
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

func (s *Server) personalFields(r *http.Request, e *metadata.Entity) []*personalField {
	blocked := s.listColumnPolicy(r.Context(), e)
	decisions := s.fieldDecisions(r.Context(), e)
	var out []*personalField
	for _, f := range e.Fields {
		if blocked[strings.ToLower(f.Name)] || decisions[f.Name].Hidden() || (e.Activity != nil && e.Activity.Field == f.Name) || !s.extraListColumnAllowed(r, f) {
			continue
		}
		field := &personalField{Name: f.Name, Label: f.DisplayName(s.resolveLang(r)), Type: string(f.Type)}
		if f.RefEntity != "" {
			target := s.reg.GetEntity(f.RefEntity)
			field.Type = "ref"
			field.Hierarchy = target.Hierarchical && target.HierarchyKind != "items_only"
		} else {
			switch f.Type {
			case metadata.FieldTypeDate, metadata.FieldTypeBool, metadata.FieldTypeNumber, metadata.FieldTypeString, metadata.FieldTypeRichText:
			default:
				continue
			}
		}
		out = append(out, field)
	}
	return out
}

func groupOp(op string) bool {
	return op == "group" || op == "groups" || op == "not_group" || op == "not_groups"
}

// Validate saved state on every read, including changes in access to linked rows.
func (s *Server) validatePersonal(r *http.Request, e *metadata.Entity, field *personalField, c storage.UserComparison) bool {
	if c.Op == "" {
		return len(c.Values) == 0
	}
	if _, _, err := c.SQL(s.store.Dialect(), e, 1); err != nil {
		return false
	}
	if field.Type != "ref" {
		return true
	}
	group := groupOp(c.Op)
	if group && !field.Hierarchy {
		return false
	}
	f := listFilterField(e, c.Field)
	target := s.reg.GetEntity(f.RefEntity)
	rows := s.appendSelectedRefOptions(r.Context(), nil, target, c.Values)
	if len(rows) != len(c.Values) {
		return false
	}
	var labels []string
	for _, row := range rows {
		if asBool(row["is_folder"]) != group {
			return false
		}
		labels = append(labels, fmt.Sprint(row["_label"]))
	}
	field.Labels = labels
	return true
}

func personalKey(e *metadata.Entity) string { return "personal-filter-v1." + string(e.Kind) }
func personalOwner(r *http.Request) string {
	if u := auth.UserFromContext(r.Context()); u != nil && u.ID != "" {
		return "id:" + u.ID
	}
	return "login:" + currentUserLogin(r)
}

func (s *Server) personalPanelFor(r *http.Request, e *metadata.Entity, p *storage.ListParams) (*personalPanel, error) {
	if !s.cfg.PersonalFilters {
		return nil, nil
	}
	panel := &personalPanel{Fields: s.personalFields(r, e)}
	raw, err := s.store.GetListUserSettings(r.Context(), personalKey(e), e.Name, personalOwner(r))
	if err != nil || raw == "" {
		return panel, err
	}
	var saved map[string]storage.UserComparison
	if err = json.Unmarshal([]byte(raw), &saved); err != nil {
		return nil, err
	}
	for _, f := range panel.Fields {
		c, ok := saved[f.Name]
		if !ok || c.Field != f.Name {
			continue
		}
		if !s.validatePersonal(r, e, f, c) {
			continue
		}
		f.Selected = true
		f.Condition = c
		panel.Selected = append(panel.Selected, f)
		if c.Op != "" {
			p.UserComparisons = append(p.UserComparisons, c)
		}
	}
	return panel, nil
}

func (s *Server) personalEntity(w http.ResponseWriter, r *http.Request) *metadata.Entity {
	if !s.cfg.PersonalFilters {
		http.NotFound(w, r)
		return nil
	}
	e := s.getEntity(w, r)
	if e == nil || !s.requirePerm(w, r, string(e.Kind), e.Name, "read") {
		return nil
	}
	return e
}

func (s *Server) personalSave(w http.ResponseWriter, r *http.Request) {
	e := s.personalEntity(w, r)
	if e == nil {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, defaultFormMemoryBytes)
	if r.ParseForm() != nil {
		http.Error(w, "Некорректный отбор", 400)
		return
	}
	var p storage.ListParams
	panel, err := s.personalPanelFor(r, e, &p)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	saved := map[string]storage.UserComparison{}
	action := r.PostForm.Get("action")
	switch action {
	case "fields":
		allowed := map[string]*personalField{}
		for _, f := range panel.Fields {
			allowed[f.Name] = f
		}
		for _, name := range r.PostForm["field"] {
			f := allowed[name]
			if f == nil {
				http.Error(w, "Недоступное поле", 400)
				return
			}
			c := f.Condition
			c.Field = name
			saved[name] = c
		}
	case "reset", "apply":
		for _, f := range panel.Selected {
			c := storage.UserComparison{Field: f.Name}
			if action == "apply" && r.PostForm.Has("on."+f.Name) {
				c.Op = r.PostForm.Get("op." + f.Name)
				c.Values = r.PostForm["v."+f.Name]
				if c.Op == "" || !s.validatePersonal(r, e, f, c) {
					http.Error(w, "Проверьте условие и значения поля «"+f.Label+"»", 400)
					return
				}
			}
			saved[f.Name] = c
		}
	default:
		http.Error(w, "Неизвестная команда", 400)
		return
	}
	b, err := json.Marshal(saved)
	if err == nil {
		err = s.store.SaveListUserSettings(r.Context(), personalKey(e), e.Name, personalOwner(r), string(b))
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	back, _ := url.Parse(listReturnURL(r, e))
	q := back.Query()
	q.Del("page")
	back.RawQuery = q.Encode()
	http.Redirect(w, r, back.RequestURI(), http.StatusSeeOther)
}

// Use the normal reference picker policies, exposing only a key and a masked label.
func (s *Server) personalChoices(w http.ResponseWriter, r *http.Request) {
	e := s.personalEntity(w, r)
	if e == nil {
		return
	}
	q := r.URL.Query()
	group := q.Get("group") == "1"
	for _, f := range s.personalFields(r, e) {
		if f.Name != q.Get("field") || f.Type != "ref" || (group && !f.Hierarchy) {
			continue
		}
		meta := listFilterField(e, f.Name)
		target := s.reg.GetEntity(meta.RefEntity)
		offset, _ := strconv.Atoi(q.Get("offset"))
		if offset < 0 {
			offset = 0
		}
		extra := storage.ListParams{OnlyFolders: group, IncludeFolders: group, Search: strings.TrimSpace(q.Get("q")), StableListOrder: true, Limit: 51, Offset: offset, AccountPriority: s.listFilterAccountPriority(r.Context(), e, meta, target)}
		// Filter in storage before pagination, alongside the normal row restrictions.
		for _, name := range slices.Sorted(maps.Keys(target.PersonalFilterChoices)) {
			value := target.PersonalFilterChoices[name]
			op := metadata.FormChoiceOpEqual
			if !value {
				op = metadata.FormChoiceOpEqualOrEmpty
			}
			extra.ChoicePredicates = append(extra.ChoicePredicates, storage.ChoicePredicate{Field: name, Op: op, Value: value})
		}
		rows, err := s.referenceOptionsWithParams(r.Context(), target, refOptionsFilter.withMarked(meta.ChoiceShowDeleted), extra)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		items := make([][2]string, 0, len(rows))
		for _, row := range rows {
			items = append(items, [2]string{refValueString(row["id"]), fmt.Sprint(row["_label"])})
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(items)
		return
	}
	http.Error(w, "Недоступное поле", 400)
}

type personalOperator struct{ Code, Text string }

func (f personalField) Operators() []personalOperator {
	ops := []personalOperator{{"eq", "Равно"}, {"ne", "Не равно"}}
	switch f.Type {
	case "date":
		ops = append(ops, personalOperator{"lt", "Меньше"}, personalOperator{"le", "Меньше или равно"}, personalOperator{"gt", "Больше"}, personalOperator{"ge", "Больше или равно"}, personalOperator{"oo", "Интервал (> и <)"}, personalOperator{"cc", "Интервал (>= и <=)"}, personalOperator{"co", "Интервал (>= и <)"}, personalOperator{"oc", "Интервал (> и <=)"})
	case "string", "richtext":
		ops = append(ops, personalOperator{"contains", "Содержит"}, personalOperator{"not_contains", "Не содержит"})
	case "ref":
		ops = append(ops, personalOperator{"in", "В списке"}, personalOperator{"not_in", "Не в списке"})
		if f.Hierarchy {
			ops = append(ops, personalOperator{"groups", "В группе из списка"}, personalOperator{"not_groups", "Не в группе из списка"}, personalOperator{"group", "В группе"}, personalOperator{"not_group", "Не в группе"})
		}
	}
	return ops
}
func (f personalField) First() string {
	if len(f.Condition.Values) > 0 {
		return f.Condition.Values[0]
	}
	return ""
}
func (f personalField) Second() string {
	if len(f.Condition.Values) > 1 {
		return f.Condition.Values[1]
	}
	return ""
}
func (f personalField) Interval() bool { return f.Type == "date" && len(f.Condition.Values) == 2 }

func (f personalField) DayOnly() bool { return f.Type == "date" && len(f.First()) == 10 }
