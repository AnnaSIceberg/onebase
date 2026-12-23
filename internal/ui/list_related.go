package ui

import (
	"context"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
	"strings"
)

// Only explicit document list paths opt in. Never infer a column from a saved setting.
func relatedListColumn(e *metadata.Entity, path string) *metadata.Field {
	if e.Kind != metadata.KindDocument {
		return nil
	}
	parts := strings.Split(path, ".")
	if len(parts) != 3 || parts[0] != "Список" || parts[2] == "" {
		return nil
	}
	source := uiFieldByNameFold(e, parts[1])
	if source == nil || source.RefEntity == "" {
		return nil
	}
	return &metadata.Field{Name: source.Name + "." + parts[2], Type: metadata.FieldTypeString}
}

func (c listColumnUI) Related() bool { return strings.Contains(c.Field.Name, ".") }

// The first hop is needed even when its own column is hidden by the user.
func listProjection(e *metadata.Entity, fields []metadata.Field) []metadata.Field {
	out := make([]metadata.Field, 0, len(fields))
	seen := map[string]bool{}
	for _, f := range fields {
		if root, _, ok := strings.Cut(f.Name, "."); ok {
			source := uiFieldByNameFold(e, root)
			if source == nil {
				continue
			}
			f = *source
		}
		if !seen[f.Name] {
			seen[f.Name] = true
			out = append(out, f)
		}
	}
	return out
}

func (s *Server) fillRelatedListColumn(ctx context.Context, e *metadata.Entity, rows []map[string]any, name string) {
	root, leaf, _ := strings.Cut(name, ".")
	source := uiFieldByNameFold(e, root)
	if source == nil || source.RefEntity == "" || s.listColumnPolicy(ctx, e)[strings.ToLower(source.Name)] {
		return
	}
	mid := s.reg.GetEntity(source.RefEntity)
	if mid == nil {
		return
	}
	child := uiFieldByNameFold(mid, leaf)
	if child == nil || child.RefEntity == "" || s.listColumnPolicy(ctx, mid)[strings.ToLower(child.Name)] {
		return
	}
	target := s.reg.GetEntity(child.RefEntity)
	if target == nil {
		return
	}
	for _, f := range displayField(target) {
		if f.PII || f.ReportPII {
			return
		}
	}
	ids := []uuid.UUID{}
	seen := map[string]bool{}
	for _, row := range rows {
		if k, id, ok := uuidFromValue(row[source.Name]); ok && !seen[k] {
			ids = append(ids, id)
			seen[k] = true
		}
	}
	links := map[string]string{}
	targets := map[string]uuid.UUID{}
	for i := 0; i < len(ids); i += refLabelBatchSize {
		refs, err := s.readableFieldsByIDs(ctx, mid, ids[i:min(i+refLabelBatchSize, len(ids))], []metadata.Field{*child})
		if err != nil {
			return
		}
		for k, ref := range refs {
			if next, id, ok := uuidFromValue(ref[child.Name]); ok {
				links[k] = next
				targets[next] = id
			}
		}
	}
	labels := map[string]string{}
	s.batchReadableLabels(ctx, target, targets, labels)
	for _, row := range rows {
		if k, _, ok := uuidFromValue(row[source.Name]); ok {
			row[name] = labels[links[k]]
		}
	}
}
