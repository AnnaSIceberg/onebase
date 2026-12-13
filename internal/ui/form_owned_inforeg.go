package ui

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

// formOwnedInfoRegisterBuiltin reads a single register attached to the saved
// form record. Neither the register name nor the owner can come from DSL arguments.
func (s *Server) formOwnedInfoRegisterBuiltin(ctx context.Context, entity *metadata.Entity, form *metadata.FormModule, id uuid.UUID) interpreter.BuiltinFunc {
	return func(args []any, _ string, _ int) (any, error) {
		if len(args) != 0 {
			return nil, fmt.Errorf("СтрокиРегистраФормы: аргументы не ожидаются")
		}
		if id == uuid.Nil {
			return []any{}, nil
		}
		binding := form.OwnedInfoRegister
		reg := s.reg.GetInfoRegister(binding.Name)
		if reg == nil || !reg.Internal || reg.Recorder || len(reg.Dimensions) == 0 {
			return nil, fmt.Errorf("неверно настроен регистр формы %s", form.Name)
		}
		// Leading owner dimension both enforces the binding and gives the
		// read an indexed prefix on SQLite and PostgreSQL.
		owner := reg.Dimensions[0]
		if reg.Periodic || !strings.EqualFold(owner.Name, binding.OwnerDimension) ||
			!strings.EqualFold(owner.RefEntity, entity.Name) {
			return nil, fmt.Errorf("неверно настроено измерение владельца регистра формы %s", form.Name)
		}
		result := []any{}
		err := s.store.WithReadSnapshot(storage.ReadOnlyContext(ctx), func(readCtx context.Context) error {
			allowed, err := s.rowAllowsIDResult(readCtx, entity, "read", id)
			if err != nil || !allowed {
				return err
			}
			if err := s.runFormReadHook(readCtx, entity, form, id); err != nil {
				return nil
			}
			rows, err := s.store.InfoRegList(readCtx, reg, storage.RegFilter{
				DimValues: map[string]any{owner.Name: id},
			})
			if err != nil {
				return err
			}
			fields := appendInfoRegFields(reg)
			decisions := s.fieldDecisionsFor(readCtx, "inforeg", reg.Name, storage.InfoRegisterPredicateEntity(reg))
			resolver := s.newDSLRefAttrResolver(ctx)
			result = make([]any, 0, len(rows))
			for _, row := range rows {
				result = append(result, newDeclaredRowThis(row, fields, resolver, decisions))
			}
			return nil
		})
		return result, err
	}
}
