package ui

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/ivantit66/onebase/internal/metadata"
)

func (s *Server) formEditPresenceBuiltin(ctx context.Context, r *http.Request, entity *metadata.Entity, form *metadata.FormModule,
	scope, event string, schema func() string, closing bool,
) interpreter.BuiltinFunc {
	return func(args []any, _ string, _ int) (any, error) {
		if len(args) != 0 {
			return nil, fmt.Errorf("ОбновитьОтметкуРедактированияФормы: аргументы не ожидаются")
		}
		if !closing && event != string(metadata.FormEventOnOpen) && event != formIdleEvent {
			return false, nil
		}
		if entity == nil || entity.Kind != metadata.KindDocument || !form.InstanceContext {
			return false, nil
		}
		user := auth.UserFromContext(r.Context())
		id, err := uuid.Parse(scope)
		if user == nil || user.Login == "" || err != nil || id == uuid.Nil {
			return false, nil
		}
		instance, _ := s.validManagedFormInstance(r, scope, schema())
		if instance == "" {
			return false, nil
		}
		reg := s.reg.GetInfoRegister(form.EditPresenceRegister)
		if !isFormEditPresenceRegister(reg, entity) {
			return nil, fmt.Errorf("неверно настроен регистр отметок формы %s", form.Name)
		}
		key := map[string]any{"Документ": id, "Пользователь": user.Login, "СеансФормы": instance}
		if closing {
			return true, s.store.InfoRegDelete(ctx, reg, key, nil)
		}
		if !s.canCtx(ctx, string(entity.Kind), entity.Name, "write") {
			return false, nil
		}
		return s.markFormEditPresence(ctx, entity, reg, id, key, user)
	}
}

func isFormEditPresenceRegister(reg *metadata.InfoRegister, entity *metadata.Entity) bool {
	if reg == nil || !reg.Internal || reg.Periodic || reg.Recorder || len(reg.Dimensions) != 3 || len(reg.Resources) != 3 {
		return false
	}
	dimensions := make(map[string]metadata.Field, len(reg.Dimensions))
	for _, field := range reg.Dimensions {
		dimensions[field.Name] = field
	}
	resources := make(map[string]metadata.Field, len(reg.Resources))
	for _, field := range reg.Resources {
		resources[field.Name] = field
	}
	return strings.EqualFold(dimensions["Документ"].RefEntity, entity.Name) &&
		dimensions["Пользователь"].Type == metadata.FieldTypeString &&
		dimensions["СеансФормы"].Type == metadata.FieldTypeString &&
		resources["Имя"].Type == metadata.FieldTypeString &&
		resources["Открыта"].Type == metadata.FieldTypeDate &&
		resources["Пульс"].Type == metadata.FieldTypeDate
}

func (s *Server) markFormEditPresence(ctx context.Context, entity *metadata.Entity, reg *metadata.InfoRegister,
	id uuid.UUID, key map[string]any, user *auth.User,
) (bool, error) {
	var marked bool
	err := s.store.WithTxScope(ctx, func(txCtx context.Context) error {
		if err := s.checkDSLRowAccess(txCtx, entity, "write", id, nil); err != nil {
			return err
		}
		locked, err := s.store.TryLockRowForWrite(txCtx, entity.Name, id)
		if err != nil || !locked {
			return err
		}
		existing, err := s.store.InfoRegGetExact(txCtx, reg, key, nil)
		if err != nil {
			return err
		}
		now := time.Now()
		opened := recordValueFold(existing, "Открыта")
		if opened == nil {
			opened = now
		}
		displayName := strings.TrimSpace(user.FullName)
		if displayName == "" {
			displayName = user.Login
		}
		if err := s.store.InfoRegSet(txCtx, reg, key, map[string]any{
			"Имя": displayName, "Открыта": opened, "Пульс": now,
		}, nil); err != nil {
			return err
		}
		marked = true
		return nil
	})
	return marked, err
}
