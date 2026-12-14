package ui

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/ivantit66/onebase/internal/exchange"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
)

// installWriteHookAppend exposes an insertion tied to the object being saved.
// Neither the manager's ordinary methods nor the user's permissions change.
func (s *Server) installWriteHookAppend(ctx context.Context, entity *metadata.Entity, obj *runtime.Object, vars map[string]any) {
	if entity == nil || entity.WriteHookInfoRegAppend == nil {
		return
	}
	rule := entity.WriteHookInfoRegAppend
	used := false
	appendRecord := interpreter.BuiltinFunc(func(args []any, _ string, _ int) (any, error) {
		if len(args) != 1 || (used && rule.Source != "self") || !storage.HasTx(ctx) || ctx.Err() != nil {
			return nil, fmt.Errorf("ДобавитьЗаписьИзХука: требуется один менеджер записи и активная транзакция ПриЗаписи")
		}
		record, ok := args[0].(*infoRegRecord)
		if !ok || record.s != s || record.ir.Recorder || !strings.EqualFold(record.ir.Name, rule.Register) {
			return nil, interpreter.ErrRowAccessDenied
		}
		if err := s.appendWriteHookRecord(record.ctx(), entity, obj, rule, record); err != nil {
			return nil, err
		}
		used = true
		return nil, nil
	})
	vars["ДобавитьЗаписьИзХука"] = appendRecord
	vars["AppendRecordFromWriteHook"] = appendRecord
}

func (s *Server) appendWriteHookRecord(ctx context.Context, entity *metadata.Entity, obj *runtime.Object,
	rule *metadata.WriteHookInfoRegAppend, record *infoRegRecord) error {
	if !storage.HasTx(ctx) {
		return interpreter.ErrRowAccessDenied
	}
	var target *metadata.Entity
	link := obj.ID
	if rule.Source == "self" {
		target = entity
	} else {
		for _, field := range entity.Fields {
			if strings.EqualFold(field.Name, rule.Reference) && field.RefEntity != "" {
				target = s.reg.GetEntity(field.RefEntity)
				break
			}
		}
		if _, id, ok := uuidFromValue(obj.Get(rule.Reference)); ok {
			link = id
		} else {
			link = uuid.Nil
		}
	}
	if target == nil || link == uuid.Nil {
		return interpreter.ErrRowAccessDenied
	}
	if err := infoRegCheckPeriod(record.ir, record.period); err != nil {
		return err
	}
	dims, resources := record.split()
	bound := false
	for _, field := range record.ir.Dimensions {
		if !strings.EqualFold(field.Name, rule.Reference) || !strings.EqualFold(field.RefEntity, target.Name) {
			continue
		}
		_, requested, valid := uuidFromValue(dims[field.Name])
		bound = valid && requested == link
		break
	}
	if !bound {
		return interpreter.ErrRowAccessDenied
	}
	row, err := s.store.GetByID(ctx, target.Name, link, target)
	if err != nil {
		return err
	}
	if row == nil || !s.rowAllowsSelected(ctx, target, row) {
		return interpreter.ErrRowAccessDenied
	}
	// A conflict never overwrites an earlier event, even under concurrent
	// transactions. Returning an error rolls back the document write as well.
	created, err := s.store.InfoRegSetIfExistingAllowed(ctx, record.ir, dims, resources, record.period, &storage.Predicate{Deny: true})
	if err != nil {
		return err
	}
	if !created {
		return fmt.Errorf("ДобавитьЗаписьИзХука: ключ записи уже существует")
	}
	return exchange.RegisterInfoRegOnSave(ctx, s.store, s.reg.ExchangePlans(), record.ir, dims, false)
}
