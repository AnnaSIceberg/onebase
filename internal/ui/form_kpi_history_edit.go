package ui

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/ivantit66/onebase/internal/exchange"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
	"github.com/shopspring/decimal"
)

const (
	kpiHistoryCatalog  = "Айсберг_Направления"
	kpiHistoryForm     = "ФормаНаправленияНеОператоров"
	kpiHistoryRegister = "А_НастройкиКатегорийМастеровKPI"
	kpiHistoryEnabled  = "РасcчитыватьКатегорииKPI" // Имя реквизита в действующей конфигурации.
	kpiHistoryMin      = "МинимальноеЗначение"
	kpiHistoryMax      = "МаксимальноеЗначение"
)

var (
	errKPIHistoryUnavailable = errors.New("Настройка KPI недоступна")
	errKPIHistoryRange       = errors.New("Укажите две числовые границы. Минимум не может быть больше максимума")
	kpiHistoryDecimal        = regexp.MustCompile(`^[+-]?[0-9]+([.,][0-9]+)?$`)
)

type kpiHistoryEditor struct {
	server    *Server
	request   *http.Request
	entity    *metadata.Entity
	direction uuid.UUID
	instance  string
	schema    string
}

type kpiHistoryExpectation struct {
	Period     time.Time
	PeriodText string
	Parameter  string
	Category   string
	Revision   string
}

// The business command exists only on the persisted direction's opted-in form
// and is unavailable in CLI, generic register forms and deferred/close events.
func (s *Server) bindKPIHistoryEdit(r *http.Request, entity *metadata.Entity, form *metadata.FormModule,
	id, event string, schema func() string, vars map[string]any) {
	if entity.Kind != metadata.KindCatalog || entity.Name != kpiHistoryCatalog ||
		form.Name != kpiHistoryForm || !form.InstanceContext ||
		(event != string(metadata.FormEventOnClick) && event != string(metadata.FormEventOnAnswer)) {
		return
	}
	direction, err := uuid.Parse(id)
	editor := kpiHistoryEditor{server: s, request: r, entity: entity, direction: direction}
	if err == nil && direction != uuid.Nil {
		editor.schema = schema()
		editor.instance, _ = s.validManagedFormInstance(r, id, editor.schema)
	}
	vars["ОткрытьСтрокуИсторииKPI"] = interpreter.BuiltinFunc(editor.open)
	vars["СохранитьСтрокуИсторииKPI"] = interpreter.BuiltinFunc(editor.save)
}

func (e kpiHistoryEditor) authorization(ctx context.Context) (*metadata.InfoRegister, *storage.Predicate, error) {
	s := e.server
	u := auth.UserFromContext(ctx)
	if e.instance == "" || u == nil ||
		!slices.ContainsFunc(u.Roles, func(role *auth.Role) bool {
			return role != nil && role.Name == "ФинансовыйРуководитель"
		}) ||
		!u.Has("catalog", e.entity.Name, "read") || !u.Has("inforeg", kpiHistoryRegister, "read") ||
		!u.Has("inforeg", kpiHistoryRegister, "update") {
		return nil, nil, errKPIHistoryUnavailable
	}
	ir := s.reg.GetInfoRegister(kpiHistoryRegister)
	if ir == nil {
		return nil, nil, errKPIHistoryUnavailable
	}
	meta := storage.InfoRegisterPredicateEntity(ir)
	fields := s.fieldDecisionsFor(ctx, "inforeg", ir.Name, meta)
	for _, field := range []string{"period", "Направление", "Параметр", "КатегорияМастераKPI", kpiHistoryMin, kpiHistoryMax} {
		if decision, _ := fieldDecisionByName(fields, field); decision.Masked() {
			return nil, nil, errKPIHistoryUnavailable
		}
	}
	// The Finance role is exempt from the general mandatory filter. This edit
	// still requires an assignment in the same complete user-card direction set.
	descriptor, err := access.UserCardReferenceSetDescriptor(&auth.UserCardSource{
		Catalog: "Пользователи", AccountField: "УчётнаяЗапись", TablePart: "СписокНаправлений",
		Column: "Направление", CompleteSet: true,
	}, e.entity, s.reg)
	if err != nil {
		return nil, nil, err
	}
	scope, err := s.store.ReadUserCardSource(ctx, descriptor, u.ID)
	if err != nil {
		return nil, nil, err
	}
	if !scope.Available || !slices.ContainsFunc(scope.Values, func(value any) bool {
		return fmt.Sprint(value) == e.direction.String()
	}) {
		return nil, nil, errKPIHistoryUnavailable
	}
	catalog, err := s.rowDecision(ctx, e.entity, "read")
	if err != nil {
		return nil, nil, err
	}
	if !catalog.Allowed {
		return nil, nil, errKPIHistoryUnavailable
	}
	cardFilter := storage.Predicate{All: []storage.Predicate{
		{Field: kpiHistoryEnabled, Op: "eq", Value: true},
		{Field: "deletion_mark", Op: "eq", Value: false},
	}}
	if catalog.Predicate != nil {
		cardFilter.All = append(cardFilter.All, *catalog.Predicate)
	}
	persisted, err := s.store.GetFieldsByIDsFiltered(ctx, e.entity, []uuid.UUID{e.direction}, nil, &cardFilter)
	if err != nil {
		return nil, nil, err
	}
	if len(persisted) != 1 {
		return nil, nil, errKPIHistoryUnavailable
	}
	filter := storage.Predicate{All: []storage.Predicate{{Field: "Направление", Op: "eq", Value: e.direction.String()}}}
	for _, op := range []string{"read", "update"} {
		access, err := s.rowDecisionFor(ctx, "inforeg", ir.Name, op, meta)
		if err != nil {
			return nil, nil, err
		}
		if !access.Allowed {
			return nil, nil, errKPIHistoryUnavailable
		}
		if access.Predicate != nil {
			filter.All = append(filter.All, *access.Predicate)
		}
	}
	return ir, &filter, nil
}

func (e kpiHistoryEditor) key(expected kpiHistoryExpectation) storage.InfoRegEditKey {
	return storage.InfoRegEditKey{Period: &expected.Period, PeriodText: expected.PeriodText, Dimensions: map[string]any{
		"Направление": e.direction.String(), "Параметр": expected.Parameter, "КатегорияМастераKPI": expected.Category,
	}}
}

func (e kpiHistoryEditor) signature(payload string) string {
	return e.server.managedFormInstanceSignature(e.request, e.schema, e.direction.String(),
		"kpi-history-edit:"+e.instance+":"+payload)
}

func (e kpiHistoryEditor) open(args []any, _ string, _ int) (any, error) {
	if len(args) != 3 {
		return nil, errKPIHistoryUnavailable
	}
	period, ok := args[0].(time.Time)
	periodText, hasPhysicalKey := args[0].(string)
	if hasPhysicalKey {
		period, ok = storage.ParseRegPeriod(periodText)
	} else if e.server.store.IsSQLite() {
		// Different TEXT keys can represent the same instant in SQLite.
		// Only the spelling projected from the selected row identifies it.
		return nil, errKPIHistoryUnavailable
	}
	parameter, hasParameter := args[1].(string)
	category, hasCategory := args[2].(string)
	if !ok || period.IsZero() || !hasParameter || parameter == "" || len(parameter) > 160 ||
		!hasCategory || category == "" || len(category) > 160 {
		return nil, errKPIHistoryUnavailable
	}
	ctx := e.request.Context()
	ir, filter, err := e.authorization(ctx)
	if err != nil {
		return nil, kpiHistoryFormError(ctx, err)
	}
	row, err := e.server.store.InfoRegReadForEdit(ctx, ir, e.key(kpiHistoryExpectation{
		Period: period, PeriodText: periodText, Parameter: parameter, Category: category,
	}), filter)
	if err != nil {
		return nil, kpiHistoryFormError(ctx, err)
	}
	if row == nil {
		return nil, errKPIHistoryUnavailable
	}
	expected := kpiHistoryExpectation{
		Period: *row.Key.Period, PeriodText: row.Key.PeriodText,
		Parameter: fmt.Sprint(row.Key.Dimensions["Параметр"]), Category: fmt.Sprint(row.Key.Dimensions["КатегорияМастераKPI"]),
		Revision: row.Revision,
	}
	raw, err := json.Marshal(expected)
	if err != nil {
		return nil, kpiHistoryFormError(ctx, err)
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	signature := e.signature(payload)
	if signature == "" {
		return nil, errKPIHistoryUnavailable
	}
	return interpreter.NewStructFromMap(map[string]any{
		"Ожидание": payload + "." + signature,
		"Минимум":  kpiHistoryBoundText(row.Row[kpiHistoryMin]), "Максимум": kpiHistoryBoundText(row.Row[kpiHistoryMax]),
	}), nil
}

func kpiHistoryBoundText(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

func kpiHistoryBound(value any) (decimal.Decimal, error) {
	text, ok := value.(string)
	text = strings.TrimSpace(text)
	if !ok || len(text) > 48 || !kpiHistoryDecimal.MatchString(text) {
		return decimal.Zero, errKPIHistoryRange
	}
	return decimal.NewFromString(strings.ReplaceAll(text, ",", "."))
}

func (e kpiHistoryEditor) save(args []any, _ string, _ int) (any, error) {
	if e.instance == "" || len(args) != 3 {
		return nil, errKPIHistoryUnavailable
	}
	token, isToken := args[0].(string)
	if !isToken || len(token) > 2048 {
		return nil, errKPIHistoryUnavailable
	}
	payload, signature, hasSignature := strings.Cut(token, ".")
	want := e.signature(payload)
	if !hasSignature || want == "" || !hmac.Equal([]byte(signature), []byte(want)) {
		return nil, errKPIHistoryUnavailable
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	var expected kpiHistoryExpectation
	if err != nil || json.Unmarshal(raw, &expected) != nil {
		return nil, errKPIHistoryUnavailable
	}
	minimum, minErr := kpiHistoryBound(args[1])
	maximum, maxErr := kpiHistoryBound(args[2])
	if minErr != nil || maxErr != nil || minimum.GreaterThan(maximum) {
		return nil, errKPIHistoryRange
	}
	s := e.server
	ctx := e.request.Context()
	err = s.store.WithTxScope(ctx, func(tx context.Context) error {
		// Hold the card row until commit on PG so a simultaneous flag change
		// cannot race the persisted check. SQLite serializes the writer.
		if s.store.IsPostgres() {
			if _, err := s.store.Exec(tx, "SELECT id FROM "+metadata.TableName(e.entity.Name)+" WHERE id = $1 FOR SHARE", e.direction.String()); err != nil {
				return err
			}
		}
		ir := s.reg.GetInfoRegister(kpiHistoryRegister)
		if ir == nil {
			return errKPIHistoryUnavailable
		}
		if err := s.store.LockInfoRegisterForPolicyWrite(tx, ir); err != nil {
			return err
		}
		ir, filter, err := e.authorization(tx)
		if err != nil {
			return err
		}
		resources := map[string]any{kpiHistoryMin: minimum, kpiHistoryMax: maximum}
		_, err = s.store.InfoRegUpdateForEdit(tx, ir, e.key(expected), expected.Revision, resources,
			filter, func(tx context.Context, before, after *storage.InfoRegEditRecord) error {
				u := auth.UserFromContext(tx)
				auditValues := func(record *storage.InfoRegEditRecord) map[string]any {
					values := map[string]any{
						"period": record.Key.Period, "Направление": e.direction.String(),
						"Параметр": record.Key.Dimensions["Параметр"], "КатегорияМастераKPI": record.Key.Dimensions["КатегорияМастераKPI"],
						kpiHistoryMin: kpiHistoryBoundText(record.Row[kpiHistoryMin]), kpiHistoryMax: kpiHistoryBoundText(record.Row[kpiHistoryMax]),
					}
					if record.Key.PeriodText != "" {
						values["period_text"] = record.Key.PeriodText
					}
					return values
				}
				if err := s.store.Log(tx, &storage.AuditEntry{
					UserID: u.ID, UserLogin: u.Login, Action: "update", EntityKind: "inforeg", EntityName: ir.Name,
					RecordID: e.direction.String(), OldValue: auditValues(before), NewValue: auditValues(after),
				}); err != nil {
					return err
				}
				return exchange.RegisterInfoRegOnSave(tx, s.store, s.reg.ExchangePlans(), ir, after.Key.Dimensions, false)
			})
		return err
	})
	if err != nil {
		return nil, kpiHistoryFormError(ctx, err)
	}
	return true, nil
}

func kpiHistoryFormError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, errKPIHistoryUnavailable), errors.Is(err, storage.ErrInfoRegEditUnavailable):
		return errKPIHistoryUnavailable
	case errors.Is(err, storage.ErrInfoRegEditConflict):
		return errors.New("Строка KPI изменилась. Откройте её заново")
	default:
		slog.ErrorContext(ctx, "KPI history form edit", "error", err)
		return errors.New("Не удалось обработать настройку KPI")
	}
}
