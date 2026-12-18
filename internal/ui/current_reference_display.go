package ui

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
)

// retainCurrentObjectRefOptions is ONLY called with the masked persisted values
// of an already authorized formEdit. A current reference is part of that object,
// even when its target is outside the selectable catalog/RLS/choice page.
// This display-only projection does not accept request IDs, grant catalog read,
// or add candidates to picker/search endpoints. Never use it for processor or
// arbitrary submitted values. Field masking still applies to the target label.
func (s *Server) retainCurrentObjectRefOptions(ctx context.Context, entity *metadata.Entity, values map[string]string, options map[string][]map[string]any) (map[string][]map[string]any, error) {
	if options == nil {
		options = make(map[string][]map[string]any)
	}
	placed := formPlacedFieldNames(pickManagedFormCtx(ctx, entity, "object"))
	for _, field := range entity.Fields {
		if field.RefEntity == "" || metadata.IsSystemRefTarget(field.RefEntity) || (placed != nil && !placed[strings.ToLower(field.Name)]) {
			continue
		}
		selected := strings.TrimSpace(values[field.Name])
		id, err := uuid.Parse(selected)
		if err != nil || id == uuid.Nil || len(selectedRefOptionsOnly(options[field.Name], selected)) != 0 {
			continue
		}
		target := s.reg.GetEntity(field.RefEntity)
		if target == nil {
			continue
		}
		// Read only presentation candidates; no whole target row enters the form.
		fields := displayField(target)
		rows, err := s.store.GetFieldsByIDs(ctx, target, []uuid.UUID{id}, fields)
		if err != nil {
			return nil, err
		}
		label := selected // retain even a dangling stored ID; never silently clear it.
		if row := rows[id.String()]; row != nil {
			s.maskRecordWithDecisions(s.currentReferenceDisplayDecisions(ctx, target), row)
			label = firstStringField(row, target)
		}
		options[field.Name] = append(options[field.Name], map[string]any{"id": selected, "_label": label, "_choice_outside_filter": true})
	}
	return options, nil
}

// FieldDecisions normally assumes that object read was already authorized and
// ignores non-reading roles. For the bound label projection, consult explicit
// label policies even when none of the user's roles grants catalog read. The
// temporary roles are inputs ONLY to the pure masking calculation; they are
// never installed in a request, interpreter or storage context.
func (s *Server) currentReferenceDisplayDecisions(ctx context.Context, target *metadata.Entity) map[string]access.FieldDecision {
	user := auth.UserFromContext(ctx)
	if user == nil || (user.IsAdmin && !access.MaskAdmin()) {
		return s.fieldDecisions(ctx, target)
	}
	kind := string(target.Kind)
	for _, role := range user.Roles {
		if role != nil && auth.PermissionHas(role.Permissions, kind, target.Name, "read") {
			return s.fieldDecisions(ctx, target)
		}
	}
	viewer := *user
	viewer.Roles = nil
	for _, role := range user.Roles {
		if role == nil || len(role.Permissions.FieldAccess.Policies(kind, target.Name)) == 0 {
			continue
		}
		viewer.Roles = append(viewer.Roles, &auth.Role{Permissions: auth.Permission{FieldAccess: role.Permissions.FieldAccess}})
	}
	if len(viewer.Roles) == 0 {
		viewer.Roles = []*auth.Role{{}}
	}
	for _, role := range viewer.Roles {
		if target.Kind == metadata.KindDocument {
			role.Permissions.Documents = map[string][]string{target.Name: {"read"}}
		} else {
			role.Permissions.Catalogs = map[string][]string{target.Name: {"read"}}
		}
	}
	return access.FieldDecisions(&viewer, kind, target.Name, target)
}

// retainPostedTPLabels is only for formEdit, after read authorization and
// masking, before any client input. Only the stored references of explicitly
// declared columns contribute labels. Never merge them into Choices.
func (s *Server) retainPostedTPLabels(ctx context.Context, entity *metadata.Entity, header map[string]string, rows map[string][]map[string]any, labels map[string]map[string][]map[string]any) {
	if entity.Kind != metadata.KindDocument || header["posted"] != "true" {
		return
	}
	form := pickManagedFormCtx(ctx, entity, "object")
	if form == nil {
		return
	}
	form.Walk(func(el *metadata.FormElement) bool {
		tp := formElementTablePart(entity, el)
		if tp == nil || labels[tp.Name] == nil {
			return true
		}
		for _, col := range el.Children {
			if col == nil || col.Kind != metadata.FormElementColumn || col.PostedLabelWhen == "" || header[col.PostedLabelWhen] != "true" {
				continue
			}
			for _, f := range tp.Fields {
				if f.RefEntity == "" || metadata.IsSystemRefTarget(f.RefEntity) || (col.DataPath != f.Name && col.DataPath != "Объект."+tp.Name+"."+f.Name) {
					continue
				}
				if target := s.reg.GetEntity(f.RefEntity); target != nil {
					opts := labels[tp.Name]
					opts[f.Name] = s.appendPostedLabels(ctx, target, opts[f.Name], selectedTPRefIDs(s.tablePartDisplayRows(ctx, entity, *tp, rows[tp.Name]), f.Name))
				}
			}
		}
		return true
	})
}

func (s *Server) appendPostedLabels(ctx context.Context, target *metadata.Entity, options []map[string]any, selected []string) []map[string]any {
	seen := make(map[uuid.UUID]bool)
	for _, opt := range options {
		if id, err := uuid.Parse(refValueString(opt["id"])); err == nil {
			seen[id] = true
		}
	}
	var ids []uuid.UUID
	for _, raw := range selected {
		if id, err := uuid.Parse(raw); err == nil && id != uuid.Nil && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return options
	}
	decisions := s.currentReferenceDisplayDecisions(ctx, target)
	for start := 0; start < len(ids); start += refLabelBatchSize {
		batch := ids[start:min(start+refLabelBatchSize, len(ids))]
		values, err := s.store.GetFieldsByIDs(ctx, target, batch, displayField(target))
		if err != nil {
			continue
		}
		for _, id := range batch {
			if row := values[id.String()]; row != nil {
				s.maskRecordWithDecisions(decisions, row)
				options = append(options, map[string]any{"id": id.String(), "_label": firstStringField(row, target), "_posted_label": true})
			}
		}
	}
	return options
}
