package ui

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

type linkedDocumentListContext struct {
	SourceName     string
	ID             uuid.UUID
	ReferenceField string
	RowFilter      *storage.Predicate
	Label          string
}

func (scope *linkedDocumentListContext) NewURL(entity *metadata.Entity) string {
	query := url.Values{
		"based_on":         {scope.SourceName},
		"based_on_id":      {scope.ID.String()},
		"_list_create":     {"1"},
		"from_linked_list": {"1"},
	}
	return "/ui/document/" + url.PathEscape(strings.ToLower(entity.Name)) + "/new?" + query.Encode()
}

// The source row and link are checked before the list is queried. A request
// filter can further restrict the list but cannot change its source.
func (s *Server) linkedDocumentList(r *http.Request, entity *metadata.Entity) (*linkedDocumentListContext, error) {
	q := r.URL.Query()
	if !q.Has("based_on") && !q.Has("based_on_id") {
		return nil, nil
	}
	id, err := uuid.Parse(q.Get("based_on_id"))
	source := s.reg.GetEntity(q.Get("based_on"))
	if err != nil || id == uuid.Nil || entity.Kind != metadata.KindDocument || source == nil ||
		!s.can(r, string(source.Kind), source.Name, "read") || !s.rowAllowsID(r.Context(), source, "read", id) {
		return nil, fmt.Errorf("linked list source unavailable")
	}
	var related bool
	for _, name := range entity.BasedOn {
		related = related || strings.EqualFold(name, source.Name)
	}
	if !related {
		return nil, fmt.Errorf("linked list relation unavailable")
	}
	var field string
	for _, candidate := range entity.Fields {
		if strings.EqualFold(candidate.RefEntity, source.Name) {
			if field != "" {
				return nil, fmt.Errorf("ambiguous linked list relation")
			}
			field = candidate.Name
		}
	}
	var rowFilter *storage.Predicate
	if field == "" {
		for i := range entity.TableParts {
			part := &entity.TableParts[i]
			for _, candidate := range part.Fields {
				if !strings.EqualFold(candidate.RefEntity, source.Name) {
					continue
				}
				if rowFilter != nil {
					return nil, fmt.Errorf("ambiguous linked list relation")
				}
				rowFilter = &storage.Predicate{TablePartExists: &storage.TablePartExists{
					Owner: entity,
					Part:  part,
					Scope: &storage.Predicate{Field: candidate.Name, Op: "eq", Value: id.String()},
				}}
			}
		}
		if rowFilter == nil {
			return nil, fmt.Errorf("linked list reference field unavailable")
		}
	}
	record, err := s.store.GetByID(r.Context(), source.Name, id, source)
	if err != nil || record == nil {
		return nil, fmt.Errorf("linked list source unavailable")
	}
	return &linkedDocumentListContext{SourceName: source.Name, ID: id, ReferenceField: field, RowFilter: rowFilter,
		Label: s.maskedRecordLabel(r.Context(), source, record)}, nil
}

func (s *Server) canCreateFromLinkedList(r *http.Request, entity *metadata.Entity) bool {
	return s.canCreateFromList(r, entity) &&
		auth.RoleScopeMatches(auth.UserFromContext(r.Context()), entity.LinkedListCreateRoles, nil, true)
}
