package ui

import (
	"context"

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
