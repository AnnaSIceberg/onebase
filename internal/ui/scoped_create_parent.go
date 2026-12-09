package ui

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"slices"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

// A folder may be visible through a special read exception that does not admit
// new items. Match the same read predicate against both the folder and a child
// whose access derives from the parent alone.
func (s *Server) scopedCreateFolderAllowed(ctx context.Context, row map[string]any, predicate *storage.Predicate) (bool, error) {
	if !asBool(row["is_folder"]) || asBool(row["deletion_mark"]) {
		return false, nil
	}
	id, _, ok := uuidFromValue(row["id"])
	if !ok {
		return false, nil
	}
	return s.matchRowPredicateResult(ctx, map[string]any{"parent_id": id}, predicate)
}

func (s *Server) checkScopedCreateParent(ctx context.Context, entity *metadata.Entity, parent string) error {
	decision, err := s.rowDecision(ctx, entity, "read")
	if err != nil {
		return err
	}
	if !decision.Allowed {
		return errSubmitRowAccessDenied
	}
	if decision.Unrestricted || parent == "" && entity.ScopedCreateRootOwner != "" {
		return nil
	}
	id, err := uuid.Parse(parent)
	if err != nil {
		return errSubmitRowAccessDenied
	}
	row, err := s.store.GetByID(ctx, entity.Name, id, entity)
	if storage.IsNotFound(err) {
		return errSubmitRowAccessDenied
	}
	if err != nil {
		return err
	}
	readable, err := s.matchRowPredicateResult(ctx, row, decision.Predicate)
	if err != nil {
		return err
	}
	if !readable {
		return errSubmitRowAccessDenied
	}
	allowed, err := s.scopedCreateFolderAllowed(ctx, row, decision.Predicate)
	if err != nil {
		return err
	}
	if !allowed {
		return errSubmitRowAccessDenied
	}
	return nil
}

type scopedFolderAncestor struct {
	label, parent string
}

func (s *Server) scopedFolderPath(ctx context.Context, entity *metadata.Entity, predicate *storage.Predicate, parent, nested string, cached map[string]scopedFolderAncestor) ([]string, error) {
	var path []string
	seen := map[string]bool{}
	for parent != "" && !seen[parent] {
		seen[parent] = true
		if label := entity.ScopedCreateParentLabels[parent]; label != "" {
			path = append(path, label)
			break
		}
		ancestor, ok := cached[parent]
		if !ok {
			ancestor.label = nested
			if id, err := uuid.Parse(parent); err == nil {
				row, err := s.store.GetByID(ctx, entity.Name, id, entity)
				if err != nil && !storage.IsNotFound(err) {
					return nil, err
				}
				if err == nil && asBool(row["is_folder"]) && !asBool(row["deletion_mark"]) {
					readable, err := s.matchRowPredicateResult(ctx, row, predicate)
					if err != nil {
						return nil, err
					}
					if readable {
						ancestor.label = s.maskedRecordLabel(ctx, entity, row)
						ancestor.parent = refValueString(row["parent_id"])
					}
				}
			}
			cached[parent] = ancestor
		}
		path = append(path, ancestor.label)
		parent = ancestor.parent
	}
	slices.Reverse(path)
	return path, nil
}

func (s *Server) chooseScopedCreateParent(w http.ResponseWriter, r *http.Request, entity *metadata.Entity, parent string) bool {
	if !entity.ScopedCreateParent {
		return false
	}
	ctx := r.Context()
	if parent != "" {
		switch err := s.checkScopedCreateParent(ctx, entity, parent); err {
		case nil:
			return false
		case errSubmitRowAccessDenied:
			s.renderForbidden(w, r)
		default:
			s.serverError(w, r, err)
		}
		return true
	}

	decision, err := s.rowDecision(ctx, entity, "read")
	if err != nil {
		s.serverError(w, r, err)
		return true
	}
	if !decision.Allowed {
		s.renderForbidden(w, r)
		return true
	}
	if decision.Unrestricted || entity.ScopedCreateRootOwner != "" && r.URL.Query().Get("without_parent") == "1" {
		return false
	}
	params := storage.ListParams{RowFilter: decision.Predicate, RowFilterEvaluated: true, OnlyFolders: true, ExcludeMarked: true}
	rows, err := s.store.List(ctx, entity.Name, entity, params)
	if err != nil {
		s.serverError(w, r, err)
		return true
	}
	type folderOption struct{ ID, Label, Code string }
	var folders []folderOption
	lang := s.resolveLang(r)
	top := s.tr(lang, "Верхний уровень")
	nested := s.tr(lang, "Вложенная папка")
	ancestors := make(map[string]scopedFolderAncestor)
	labels := make(map[string]int)
	for _, row := range rows {
		allowed, err := s.scopedCreateFolderAllowed(ctx, row, decision.Predicate)
		if err != nil {
			s.serverError(w, r, err)
			return true
		}
		if allowed {
			path, err := s.scopedFolderPath(ctx, entity, decision.Predicate, refValueString(row["parent_id"]), nested, ancestors)
			if err != nil {
				s.serverError(w, r, err)
				return true
			}
			if len(path) == 0 {
				path = append(path, top)
			}
			label := strings.Join(append(path, s.maskedRecordLabel(ctx, entity, row)), " / ")
			code, _ := row["код"].(string)
			folders = append(folders, folderOption{ID: refValueString(row["id"]), Label: label, Code: code})
			labels[label]++
		}
	}
	withCode := make(map[string]int)
	for i := range folders {
		folder := &folders[i]
		if labels[folder.Label] > 1 && folder.Code != "" {
			folder.Label += " (" + folder.Code + ")"
		}
		withCode[folder.Label]++
	}
	for i := range folders {
		folder := &folders[i]
		if withCode[folder.Label] > 1 {
			folder.Label += " (" + folder.ID + ")"
		}
	}
	listURL := "/ui/catalog/" + url.PathEscape(strings.ToLower(entity.Name))
	query := r.URL.Query()
	query.Del("parent")
	query.Del("without_parent")
	data := map[string]any{"Entity": entity, "Folders": folders, "Query": query, "ListURL": listURL}
	if entity.ScopedCreateRootOwner != "" {
		root := r.URL.Query()
		root.Del("parent")
		root.Set("without_parent", "1")
		data["RootURL"] = listURL + "/new?" + root.Encode()
	}
	s.render(w, r, "scoped-create-parent", data)
	return true
}

const tplScopedCreateParent = `
{{define "scoped-create-parent"}}
{{template "head" .}}{{template "nav" .}}
<main style="max-width:560px;margin:2rem auto;padding:0 1rem">
  <h1>{{t .Lang "Выберите папку"}}</h1>
  {{if .Folders}}
  <form method="get" action="{{.ListURL}}/new">
    {{range $key, $values := .Query}}{{range $values}}<input type="hidden" name="{{$key}}" value="{{.}}">{{end}}{{end}}
    <div class="form-group">
      <label for="scoped-create-parent">{{t .Lang "Группа"}}</label>
      <select id="scoped-create-parent" name="parent" required autofocus>
        <option value="">{{t .Lang "Выберите папку"}}</option>
        {{range .Folders}}<option value="{{.ID}}">{{.Label}}</option>{{end}}
      </select>
    </div>
    <button class="btn btn-primary" type="submit">{{t .Lang "Продолжить"}}</button>
    <a class="btn" href="{{.ListURL}}">{{t .Lang "Отмена"}}</a>
  </form>
  {{else}}
  <p>{{t .Lang "Нет доступных папок"}}</p>
  <a class="btn" href="{{.ListURL}}">{{t .Lang "Отмена"}}</a>
  {{end}}
  {{with .RootURL}}<a class="btn" href="{{.}}">{{t $.Lang "Продолжить без группы"}}</a>{{end}}
</main>
</div></body></html>
{{end}}
`
