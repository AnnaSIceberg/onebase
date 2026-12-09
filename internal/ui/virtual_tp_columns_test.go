package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
	"github.com/ivantit66/onebase/internal/widget"
)

// Виртуальная колонка ТЧ (#845): реквизит по ссылке из строки показывается, но
// не хранится. Проверяем ровно тем путём, которым её видит пользователь —
// GET карточки документа, а не вызовом хелпера напрямую.
func virtualColumnFixture(t *testing.T) (*Server, *metadata.Entity, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	db, err := storage.ConnectSQLite(ctx, filepath.Join(t.TempDir(), "vc.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	client := &metadata.Entity{
		Name: "Клиент", Kind: metadata.KindCatalog,
		Fields: []metadata.Field{
			{Name: "Наименование", Type: metadata.FieldTypeString},
			{Name: "Код", Type: metadata.FieldTypeString},
		},
	}
	order := &metadata.Entity{
		Name: "Заказ", Kind: metadata.KindDocument,
		Fields: []metadata.Field{{Name: "Дата", Type: metadata.FieldTypeDate}},
		TableParts: []metadata.TablePart{{
			Name: "Строки",
			Fields: []metadata.Field{
				{Name: "Клиент", Type: metadata.FieldType("reference:Клиент"), RefEntity: "Клиент"},
				{Name: "Сумма", Type: metadata.FieldTypeNumber},
			},
		}},
	}
	order.Forms = []*metadata.FormModule{{
		Name: "ФормаОбъекта", Kind: "object", EntityName: order.Name,
		LayoutKind: metadata.FormLayoutManaged,
		Elements: []*metadata.FormElement{{
			Kind: metadata.FormElementTablePart, Name: "Строки", DataPath: "Объект.Строки",
			VirtualColumns: []metadata.FormVirtualColumn{{
				Name: "КодКлиента", DataPath: "Клиент.Код",
				TitleMap: map[string]string{"ru": "Код клиента"}, Width: 90,
			}},
		}},
	}}

	if err := db.Migrate(ctx, []*metadata.Entity{client, order}); err != nil {
		t.Fatal(err)
	}
	clientID := uuid.New()
	if err := db.Upsert(ctx, client.Name, clientID,
		map[string]any{"Наименование": "ООО Ромашка", "Код": "К-000042"}, client); err != nil {
		t.Fatal(err)
	}
	orderID := uuid.New()
	if err := db.Upsert(ctx, order.Name, orderID, map[string]any{"Дата": time.Now()}, order); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertTablePartRows(ctx, order.Name, "Строки", orderID, []map[string]any{
		{"Клиент": clientID.String(), "Сумма": 100},
		{"Клиент": nil, "Сумма": 200}, // строка без ссылки — рабочее состояние ввода
	}, order.TableParts[0]); err != nil {
		t.Fatal(err)
	}

	reg := runtime.NewRegistry()
	reg.Load(runtime.LoadOptions{Entities: []*metadata.Entity{client, order}})
	s := &Server{
		store:       db,
		reg:         reg,
		messages:    NewMessageStore(),
		widgetCache: widget.NewCache(time.Minute),
	}
	return s, order, orderID
}

func virtualColumnFormHTML(t *testing.T, s *Server, entity *metadata.Entity, id uuid.UUID) string {
	t.Helper()
	return virtualColumnFormHTMLAs(t, s, entity, id, &auth.User{Login: "admin", IsAdmin: true})
}

func virtualColumnFormHTMLAs(t *testing.T, s *Server, entity *metadata.Entity, id uuid.UUID, user *auth.User) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet,
		"/ui/document/"+entity.Name+"/"+id.String(), nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("kind", "document")
	rctx.URLParams.Add("entity", entity.Name)
	rctx.URLParams.Add("id", id.String())
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	req = req.WithContext(auth.ContextWithUser(req.Context(), user))
	rec := httptest.NewRecorder()
	s.formEdit(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("карточка документа вернула %d: %s", rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

func TestVirtualTPColumn_ЗначениеИКолонкаНаФорме(t *testing.T) {
	s, order, orderID := virtualColumnFixture(t)
	html := virtualColumnFormHTML(t, s, order, orderID)

	cols := parseManagedTPColumns(t, html)
	var virtual *managedTPColumnJSON
	for i := range cols {
		if cols[i].ID == "КодКлиента" {
			virtual = &cols[i]
		}
	}
	if virtual == nil {
		t.Fatalf("виртуальной колонки нет в data-sg-cols: %+v", cols)
	}
	if !virtual.Virtual {
		t.Error("колонка не помечена virtual — клиент разрешит её редактировать и отправит на запись")
	}
	if virtual.Name != "Код клиента" {
		t.Errorf("подпись колонки = %q, ожидалась «Код клиента»", virtual.Name)
	}
	// Хранимые колонки идут первыми и в прежнем порядке.
	if len(cols) != 3 || cols[0].ID != "Клиент" || cols[1].ID != "Сумма" {
		t.Errorf("порядок колонок изменился: %+v", cols)
	}

	rows := parseManagedTPRows(t, html)
	if len(rows) != 2 {
		t.Fatalf("строк ТЧ %d, ожидалось 2", len(rows))
	}
	if got := rows[0]["КодКлиента"]; got != "К-000042" {
		t.Errorf("значение виртуальной колонки = %v, ожидалось К-000042", got)
	}
	// Пустая ссылка — пустая ячейка, без маркера: «—» читался бы как значение.
	if got := rows[1]["КодКлиента"]; got != "" {
		t.Errorf("строка без ссылки получила значение %v, ожидалась пустая ячейка", got)
	}
}

// Гарантия «не пишется»: подделанный payload с именем виртуальной колонки не
// доезжает до табличной части. Клиент её не отправляет, но проверять надо
// сервер — на него приходит что угодно.
func TestVirtualTPColumn_ПодделанныйPayloadНеПишется(t *testing.T) {
	_, order, orderID := virtualColumnFixture(t)
	form := order.Forms[0]

	body := strings.NewReader(
		`tp_json.Строки=[{"Клиент":"","Сумма":"5","КодКлиента":"ПОДДЕЛКА"}]`)
	req := httptest.NewRequest(http.MethodPost, "/ui/document/Заказ/"+orderID.String(), body)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := req.ParseForm(); err != nil {
		t.Fatal(err)
	}
	rows, err := parseTablePartRowsForManagedForm(req, order, form, true)
	if err != nil {
		t.Fatalf("разбор payload: %v", err)
	}
	if len(rows["Строки"]) != 1 {
		t.Fatalf("строк %d, ожидалась 1", len(rows["Строки"]))
	}
	for key := range rows["Строки"][0] {
		if strings.EqualFold(key, "КодКлиента") {
			t.Fatalf("виртуальная колонка доехала до записи: %#v", rows["Строки"][0])
		}
	}
}

// parseManagedTPRows достаёт строки ТЧ из data-sg-rows отрисованной формы.
func parseManagedTPRows(t *testing.T, htmlOut string) []map[string]any {
	t.Helper()
	const prefix = `data-sg-rows='`
	start := strings.Index(htmlOut, prefix)
	if start < 0 {
		t.Fatal("data-sg-rows не найден")
	}
	start += len(prefix)
	end := strings.Index(htmlOut[start:], `'`)
	if end < 0 {
		t.Fatal("data-sg-rows не закрыт")
	}
	raw := html.UnescapeString(htmlOut[start : start+end])
	var rows []map[string]any
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatalf("data-sg-rows невалиден (%q): %v", raw, err)
	}
	return rows
}

// Доступ к целевому объекту проверяется отдельно от подписи. Подпись чужой
// записи UI отдаёт и сегодня, но виртуальная колонка показывает ПРОИЗВОЛЬНЫЙ
// реквизит — расширять на него исторический зазор нельзя. Строка, закрытая
// строковой политикой, даёт пустую ячейку.
func TestVirtualTPColumn_СтрокаЗакрытаяПолитикойНеПоказывается(t *testing.T) {
	s, order, orderID := virtualColumnFixture(t)

	restricted := &auth.User{Login: "u", Roles: []*auth.Role{{
		Permissions: auth.Permission{
			Documents: map[string][]string{"Заказ": {"read", "write"}},
			Catalogs:  map[string][]string{"Клиент": {"read"}},
			RowAccess: auth.RowAccess{Catalogs: map[string]auth.RowPolicies{
				"Клиент": {"read": {Field: "Код", Op: "eq", Value: auth.RowValue{Literal: "другой-код"}}},
			}},
		},
	}}}
	req := httptest.NewRequest(http.MethodGet, "/ui/document/Заказ/"+orderID.String(), nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("kind", "document")
	rctx.URLParams.Add("entity", order.Name)
	rctx.URLParams.Add("id", orderID.String())
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	req = req.WithContext(auth.ContextWithUser(req.Context(), restricted))
	rec := httptest.NewRecorder()
	s.formEdit(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("карточка вернула %d: %s", rec.Code, rec.Body.String())
	}
	rows := parseManagedTPRows(t, rec.Body.String())
	if len(rows) == 0 {
		t.Fatal("строки ТЧ не отрисованы")
	}
	if got := rows[0]["КодКлиента"]; got != "" {
		t.Fatalf("реквизит недоступной строки показан: %v", got)
	}
}

func TestVirtualTPColumn_NoGridPublishesVirtualSchema(t *testing.T) {
	s, order, orderID := virtualColumnFixture(t)
	order.Forms[0].Elements[0].NoGrid = true
	htmlOut := virtualColumnFormHTML(t, s, order, orderID)

	const prefix = `data-tp-virtual-cols="`
	start := strings.Index(htmlOut, prefix)
	if start < 0 {
		t.Fatal("no_grid tbody не содержит схему виртуальных колонок")
	}
	start += len(prefix)
	end := strings.Index(htmlOut[start:], `"`)
	if end < 0 {
		t.Fatal("атрибут data-tp-virtual-cols не закрыт")
	}
	var names []string
	if err := json.Unmarshal([]byte(html.UnescapeString(htmlOut[start:start+end])), &names); err != nil {
		t.Fatalf("data-tp-virtual-cols содержит невалидный JSON: %v", err)
	}
	if len(names) != 1 || names[0] != "КодКлиента" {
		t.Fatalf("неверная схема виртуальных колонок: %#v", names)
	}
	if !strings.Contains(htmlOut, `data-ob-virtual-col="КодКлиента">К-000042</td>`) {
		t.Fatal("начальный no_grid render потерял значение виртуальной колонки")
	}
}

func TestFormElementTablePartRequiresTablePartKind(t *testing.T) {
	entity := &metadata.Entity{TableParts: []metadata.TablePart{{Name: "Строки"}}}
	el := &metadata.FormElement{
		Kind: metadata.FormElementField, DataPath: "Объект.Строки",
	}
	if got := formElementTablePart(entity, el); got != nil {
		t.Fatalf("элемент kind=%q принят как табличная часть: %+v", el.Kind, got)
	}
}

func TestApplyVirtualTPColumns_SkipsReservedNames(t *testing.T) {
	s, order, orderID := virtualColumnFixture(t)
	loaded := parseManagedTPRows(t, virtualColumnFormHTML(t, s, order, orderID))
	for _, name := range []string{
		"_OrD", "_obRowClass", "_obCellClasses",
		"_form_row_class", "_form_cell_classes", "__Proto__",
	} {
		t.Run(name, func(t *testing.T) {
			rows := map[string][]map[string]any{
				"Строки": {{"Клиент": loaded[0]["Клиент"]}},
			}
			form := &metadata.FormModule{Elements: []*metadata.FormElement{{
				Kind: metadata.FormElementTablePart, DataPath: "Объект.Строки",
				VirtualColumns: []metadata.FormVirtualColumn{{Name: name, DataPath: "Клиент.Код"}},
			}}}
			s.applyVirtualTPColumns(context.Background(), order, form, rows, nil)
			if _, exists := rows["Строки"][0][name]; exists {
				t.Fatalf("runtime материализовал служебную колонку: %#v", rows["Строки"][0])
			}
		})
	}
}

func TestVirtualTPColumn_StoredFieldCollisionFailsClosed(t *testing.T) {
	s, order, orderID := virtualColumnFixture(t)
	order.Forms[0].Elements[0].VirtualColumns = []metadata.FormVirtualColumn{
		{Name: "Сумма", DataPath: "Клиент.Код"},
		{Name: " Невалидная ", DataPath: "Клиент.Код"},
		{Name: "_form_row_class", DataPath: "Клиент.Код"},
		{Name: "КодКлиента", DataPath: "Клиент.Код"},
		{Name: "кодклиента", DataPath: "Клиент.Наименование"},
	}

	htmlOut := virtualColumnFormHTML(t, s, order, orderID)
	cols := parseManagedTPColumns(t, htmlOut)
	ids := make([]string, 0, len(cols))
	for _, col := range cols {
		ids = append(ids, col.ID)
	}
	if strings.Join(ids, ",") != "Клиент,Сумма,КодКлиента" {
		t.Fatalf("коллизионная виртуальная колонка попала в схему: %v", ids)
	}
	rows := parseManagedTPRows(t, htmlOut)
	if got := rows[0]["Сумма"]; fmt.Sprint(got) != "100" {
		t.Fatalf("проекция перезаписала хранимый реквизит ТЧ: %v", got)
	}
}

func TestApplyVirtualTPColumns_ClearsStaleProjectionOnEarlyExit(t *testing.T) {
	s, order, _ := virtualColumnFixture(t)
	rows := map[string][]map[string]any{
		"Строки": {{"Клиент": nil, "КодКлиента": "STALE"}},
	}
	form := &metadata.FormModule{Elements: []*metadata.FormElement{{
		Kind: metadata.FormElementTablePart, DataPath: "Объект.Строки",
		VirtualColumns: []metadata.FormVirtualColumn{{Name: "КодКлиента", DataPath: "Клиент.Код"}},
	}}}

	s.applyVirtualTPColumns(context.Background(), order, form, rows, nil)
	if got := rows["Строки"][0]["КодКлиента"]; got != "" {
		t.Fatalf("ранний выход сохранил устаревшую проекцию: %v", got)
	}
}

func TestApplyVirtualTPColumns_FirstValidBindingWinsAcrossViews(t *testing.T) {
	s, order, orderID := virtualColumnFixture(t)
	loaded := parseManagedTPRows(t, virtualColumnFormHTML(t, s, order, orderID))
	rows := map[string][]map[string]any{
		"Строки": {{"Клиент": loaded[0]["Клиент"]}},
	}
	form := &metadata.FormModule{Elements: []*metadata.FormElement{
		{
			Kind: metadata.FormElementTablePart, Name: "НекорректныйВид", DataPath: "Объект.Строки",
			VirtualColumns: []metadata.FormVirtualColumn{{Name: "Проекция", DataPath: "Нет.Код"}},
		},
		{
			Kind: metadata.FormElementTablePart, Name: "ОсновнойВид", DataPath: "Объект.Строки",
			VirtualColumns: []metadata.FormVirtualColumn{{Name: "Проекция", DataPath: "Клиент.Код"}},
		},
		{
			Kind: metadata.FormElementTablePart, Name: "КонфликтующийВид", DataPath: "Объект.Строки",
			VirtualColumns: []metadata.FormVirtualColumn{{Name: "Проекция", DataPath: "Клиент.Наименование"}},
		},
	}}
	s.applyVirtualTPColumns(context.Background(), order, form, rows, nil)
	if got := rows["Строки"][0]["Проекция"]; got != "К-000042" {
		t.Fatalf("последующее представление перезаписало первый валидный binding: %v", got)
	}
}

func TestComputedVirtualTPColumnRenderAndEvent(t *testing.T) {
	s, order, id := virtualColumnFixture(t)
	s.interp = interpreter.New()
	form := order.Forms[0]
	form.Handlers = map[metadata.FormEventType]string{metadata.FormEventOnOpen: "Открытие"}
	table := form.Elements[0]
	table.VirtualColumnsProc = "Колонки"
	table.VirtualColumns = append(table.VirtualColumns, metadata.FormVirtualColumn{Name: "Результат"})
	form.ProgramAST = mustParse(t, `
Функция Колонки()
    Результат = Новый Массив;
    Если НЕ ЗначениеЗаполнено(Объект.Ссылка) Тогда Возврат Результат; КонецЕсли;
    Для Каждого С Из Объект.Строки Цикл
        Результат.Добавить(Новый Структура("Результат,Сумма,Лишнее", "значение " + Строка(С.Сумма), "подмена", "не показывать"));
        С.Сумма = 999;
    КонецЦикла;
    Возврат Результат;
КонецФункции
Процедура Открытие()
КонецПроцедуры
`)
	check := func(rows []map[string]any) {
		t.Helper()
		if len(rows) != 2 || rows[0]["Результат"] != "значение 100" || rows[1]["Результат"] != "значение 200" {
			t.Fatalf("computed data: %v", rows)
		}
		if rows[0]["Сумма"] == "подмена" || fmt.Sprint(rows[0]["Сумма"]) != "100" || rows[0]["Лишнее"] != nil {
			t.Fatalf("computed data changed native values or exposed an undeclared column: %v", rows)
		}
	}
	check(parseManagedTPRows(t, virtualColumnFormHTML(t, s, order, id)))

	values := url.Values{"_event": {"ПриОткрытии"}, "_id": {id.String()}}
	req := httptest.NewRequest(http.MethodPost, "/ui/document/"+order.Name+"/form-event", strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rc := chi.NewRouteContext()
	rc.URLParams.Add("kind", "document")
	rc.URLParams.Add("entity", order.Name)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rc))
	rec := httptest.NewRecorder()
	s.handleManagedFormEvent(rec, req)
	response := decodeFormEventResponse(t, rec.Body.Bytes())
	if !response.OK {
		t.Fatalf("event failed: %s", rec.Body.String())
	}
	check(response.TableParts["Строки"])

	form.ProgramAST = mustParse(t, `
Функция Колонки()
    Объект.Строки.Очистить();
    Объект.Записать();
    Возврат Новый Массив;
КонецФункции
`)
	rows := parseManagedTPRows(t, virtualColumnFormHTML(t, s, order, id))
	if len(rows) != 2 || rows[0]["Результат"] != "" {
		t.Fatalf("projection with forbidden write: %v", rows)
	}
}

func TestComputedVirtualTPColumnReadGrantConfinedToRoleAndInvocation(t *testing.T) {
	s, order, id := virtualColumnFixture(t)
	s.interp = interpreter.New()
	register := stateInfoReg(false, false)
	ctx := context.Background()
	if err := s.store.MigrateInfoRegisters(ctx, []*metadata.InfoRegister{register}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.InfoRegSet(ctx, register, map[string]any{"Узел": "Один"},
		map[string]any{"Состояние": "Показ"}, nil); err != nil {
		t.Fatal(err)
	}
	s.reg.Load(runtime.LoadOptions{Entities: s.reg.Entities(), InfoRegs: []*metadata.InfoRegister{register}})

	form := order.Forms[0]
	table := form.Elements[0]
	table.VirtualColumnsProc = "Колонки"
	table.VirtualColumns = []metadata.FormVirtualColumn{{Name: "Результат"}}
	table.VirtualColumnsSourceRead = map[string][]string{"Финансы": {register.Name}}
	const query = "ВЫБРАТЬ Состояние ИЗ РегистрСведений.СостояниеУзлов"
	form.ProgramAST = mustParse(t, `
Функция Колонки()
    Запрос = Новый Запрос;
    Запрос.Текст = "`+query+`";
    Результат = Новый Массив;
    Для Каждого С Из Запрос.Выполнить() Цикл
        Результат.Добавить(Новый Структура("Результат", С.Состояние));
    КонецЦикла;
    Результат.Добавить(Новый Структура);
    Возврат Результат;
КонецФункции
`)
	for _, tc := range []struct{ role, expected string }{{"Финансы", "Показ"}, {"ДругаяРоль", ""}} {
		t.Run(tc.role, func(t *testing.T) {
			user := &auth.User{Login: tc.role, Roles: []*auth.Role{{
				Name:        tc.role,
				Permissions: auth.Permission{Documents: map[string][]string{order.Name: {"read"}}},
			}}}
			rows := parseManagedTPRows(t, virtualColumnFormHTMLAs(t, s, order, id, user))
			if got := rows[0]["Результат"]; got != tc.expected {
				t.Fatalf("computed data: %v, want %q", got, tc.expected)
			}
			if _, err := s.compileDSLQueryWithRowAccess(auth.ContextWithUser(ctx, user), query, nil); err == nil {
				t.Fatal("projection read grant escaped its invocation")
			}
		})
	}
}
