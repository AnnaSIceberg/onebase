package ui

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
)

func (s *Server) getTablePartRowsForRead(ctx context.Context, entity *metadata.Entity, part metadata.TablePart, id uuid.UUID) ([]map[string]any, error) {
	filter, err := access.TablePartReadFilter(ctx, auth.UserFromContext(ctx), part, access.RuntimeContext(s.reg, s.store))
	if err != nil {
		return nil, err
	}
	return s.store.GetTablePartRowsForRead(ctx, entity.Name, part.Name, id, part, filter)
}

// tablePartDisplayRows masks a presentation copy of a table part.
// Stored and runtime rows must retain their original values for server handlers.
func (s *Server) tablePartDisplayRows(ctx context.Context, entity *metadata.Entity, part metadata.TablePart, rows []map[string]any) []map[string]any {
	if len(rows) == 0 {
		return rows
	}
	fields := make([]metadata.Field, len(part.Fields))
	for i, field := range part.Fields {
		fields[i] = field
		fields[i].Name = part.Name + "." + field.Name
	}
	meta := &metadata.Entity{Name: entity.Name, Kind: entity.Kind, Fields: fields}
	decisions := s.fieldDecisionsFor(ctx, string(entity.Kind), entity.Name, meta)
	if decision, ok := fieldDecisionByName(decisions, part.Name); ok && decision.Masked() {
		return nil
	}
	columns := make(map[string]access.FieldDecision)
	for i, field := range fields {
		if decision, ok := fieldDecisionByName(decisions, field.Name); ok && decision.Masked() {
			columns[part.Fields[i].Name] = decision
		}
	}
	if len(columns) == 0 {
		return rows
	}
	masked := cloneTablePartRows(rows)
	access.MaskRecords(columns, masked)
	return masked
}

func (s *Server) maskFormTableParts(ctx context.Context, entity *metadata.Entity, rows map[string][]map[string]any) {
	if entity == nil || len(rows) == 0 {
		return
	}
	for name, partRows := range rows {
		for _, part := range entity.TableParts {
			if strings.EqualFold(name, part.Name) {
				rows[name] = s.tablePartDisplayRows(ctx, entity, part, partRows)
				break
			}
		}
	}
}
