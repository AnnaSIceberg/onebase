package ui

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
)

const returnToBasisParam = "_return_to_basis"

// directDocumentBasis identifies a document opened on an explicit basis in pages mode.
func directDocumentBasis(r *http.Request, entity *metadata.Entity) (string, uuid.UUID, bool) {
	query := r.URL.Query()
	if entity.Kind != metadata.KindDocument || query.Get(returnToBasisParam) != "1" ||
		query.Has(listReturnParam) || query.Get("from_linked_list") == "1" || query.Get("_popup") == "1" {
		return "", uuid.Nil, false
	}
	id, err := uuid.Parse(query.Get("based_on_id"))
	if err != nil || id == uuid.Nil {
		return "", uuid.Nil, false
	}
	for _, source := range entity.BasedOn {
		if strings.EqualFold(source, query.Get("based_on")) {
			return source, id, true
		}
	}
	return "", uuid.Nil, false
}

func (s *Server) documentFormReturnURL(r *http.Request, entity *metadata.Entity) string {
	list := listActionReturnURL(r, entity)
	name, id, ok := directDocumentBasis(r, entity)
	if !ok || list != listURL(entity) {
		return list
	}
	source := s.reg.GetEntity(name)
	if source == nil || source.Kind != metadata.KindDocument || !s.can(r, string(source.Kind), source.Name, "read") {
		return list
	}
	row, err := s.store.GetByID(r.Context(), source.Name, id, source)
	if err != nil || row == nil || !s.rowAllowsSelected(r.Context(), source, row) {
		return list
	}
	return listURL(source) + "/" + id.String()
}

// A normal save reloads the document. Carry its basis through that redirect so
// the later close behaves the same as it did on the new form.
func withDocumentFormReturnURL(r *http.Request, entity *metadata.Entity, target string) string {
	next := withListReturnURL(r, entity, target)
	name, id, ok := directDocumentBasis(r, entity)
	if !ok || listActionReturnURL(r, entity) != listURL(entity) {
		return next
	}
	u, err := url.Parse(next)
	if err != nil {
		return next
	}
	query := u.Query()
	query.Set(returnToBasisParam, "1")
	query.Set("based_on", name)
	query.Set("based_on_id", id.String())
	u.RawQuery = query.Encode()
	return u.String()
}
