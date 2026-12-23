package ui

import (
	"context"
	"strings"

	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
)

// entityForListQuery limits the form's default order to list routes. It keeps the
// registry order available to reference pickers and callers outside those routes.
func entityForListQuery(ctx context.Context, entity *metadata.Entity) (*metadata.Entity, bool) {
	form := pickManagedFormCtx(ctx, entity, "list")
	if form == nil || len(form.ListOrderBy) == 0 {
		return entity, false
	}
	view := *entity
	view.OrderBy = form.ListOrderBy
	return &view, true
}

// A request-local metadata view lets existing column/tile/detail helpers use
// the same selected list form as filtering and row styling, without mutating
// the registry or changing any object form. This view is never persisted.
func entityWithUserListForm(ctx context.Context, e *metadata.Entity) *metadata.Entity {
	if e == nil {
		return nil
	}
	selected := pickManagedFormCtx(ctx, e, "list")
	if selected == nil || (len(selected.Roles) == 0 && len(selected.ExceptRoles) == 0) {
		return e
	}
	view := *e
	form := *selected
	form.Roles = nil
	form.ExceptRoles = nil
	view.Forms = make([]*metadata.FormModule, 0, len(e.Forms))
	added := false
	for _, f := range e.Forms {
		if f != nil && strings.EqualFold(f.Kind, "list") {
			if !added {
				view.Forms = append(view.Forms, &form)
				added = true
			}
			continue
		}
		view.Forms = append(view.Forms, f)
	}
	return &view
}

// listFieldView narrows only list requests. Keep the registry intact for
// document forms and other users. Old settings cannot re-add missing fields.
func listFieldView(ctx context.Context, e *metadata.Entity) *metadata.Entity {
	if e == nil {
		return nil
	}
	user := auth.UserFromContext(ctx)
	var view *metadata.Entity
	for i, field := range e.Fields {
		if access.ListRoleHidden(user, field) {
			if view == nil {
				copyEntity := *e
				view = &copyEntity
				view.Fields = append([]metadata.Field(nil), e.Fields[:i]...)
			}
			continue
		}
		if view != nil {
			view.Fields = append(view.Fields, field)
		}
	}
	if view != nil {
		return view
	}
	return e
}
