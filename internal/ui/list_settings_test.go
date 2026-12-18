package ui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
	"github.com/xuri/excelize/v2"
	"golang.org/x/net/html"
)

func TestListSettingsAdditionalFieldsThroughHTTP(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		doc := &metadata.Entity{Name: "SalesOrder", Kind: metadata.KindDocument, ListForm: []string{"Caption"}, ListFilters: []string{"Caption"},
			ListColumnExclude: []string{"WorkflowFlag"},
			Fields: []metadata.Field{
				{Name: "Caption", Type: metadata.FieldTypeString},
				{Name: "Master", Type: "reference:Master", RefEntity: "Master"},
				{Name: "Phone", Type: metadata.FieldTypeString, PII: true},
				{Name: "Address", Type: metadata.FieldTypeString, ReportPII: true},
				{Name: "WorkflowFlag", Type: metadata.FieldTypeBool},
				{Name: "ImportKey", Type: metadata.FieldTypeString, ListHidden: true},
				{Name: "Masked", Type: metadata.FieldTypeString},
			}}
		master := &metadata.Entity{Name: "Master", Kind: metadata.KindCatalog, Fields: []metadata.Field{
			{Name: "Наименование", Type: metadata.FieldTypeString},
			{Name: "Scope", Type: metadata.FieldTypeString},
		}}
		s := newSubmitTestServerOn(t, db, []*metadata.Entity{doc, master})
		router := chi.NewRouter()
		s.Mount(router)
		user := &auth.User{Login: "manager", Roles: []*auth.Role{{Name: "manager", Permissions: auth.Permission{
			Documents: map[string][]string{doc.Name: {"read"}},
			Catalogs:  map[string][]string{master.Name: {"read"}},
			RowAccess: auth.RowAccess{Catalogs: map[string]auth.RowPolicies{
				master.Name: {"read": {Field: "Scope", Op: "eq", Value: auth.RowValue{User: "login"}}},
			}},
			FieldAccess: auth.FieldAccess{Documents: map[string]auth.FieldPolicies{
				doc.Name: {"Masked": {Read: "hide"}},
			}},
		}}}}
		path := "/ui/document/salesorder"
		request := func(method, suffix string, form url.Values) *httptest.ResponseRecorder {
			req := httptest.NewRequest(method, path+suffix, strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req.WithContext(auth.ContextWithUser(req.Context(), user)))
			return rec
		}
		req := httptest.NewRequest(http.MethodGet, path, nil)
		var deniedRef string
		for _, scope := range []string{"manager", "other"} {
			ref := uuid.New()
			if err := db.Upsert(req.Context(), master.Name, ref, map[string]any{
				"Наименование": "master-" + scope, "Scope": scope,
			}, master); err != nil {
				t.Fatal(err)
			}
			if err := db.Upsert(req.Context(), doc.Name, uuid.New(), map[string]any{
				"Caption": "row-" + scope, "Master": ref.String(), "Phone": "private-phone",
				"Address": "private-address", "ImportKey": "private-import", "Masked": "private-masked",
			}, doc); err != nil {
				t.Fatal(err)
			}
			if scope == "other" {
				deniedRef = ref.String()
			}
		}
		rec := request(http.MethodGet, "/list-settings/fields", nil)
		var options []struct{ Name string }
		if want := "Master"; rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &options) != nil ||
			len(options) != 1 || options[0].Name != want {
			t.Fatalf("available columns: %d %s", rec.Code, rec.Body.String())
		}
		before := request(http.MethodGet, "", nil)
		if strings.Contains(before.Body.String(), `data-ob-ls-field="Master"`) {
			t.Fatal("optional field displayed by default")
		}
		prefs := url.Values{"__list_settings": {`{"columns":[{"field":"Master","visible":true},{"field":"Phone","visible":true},{"field":"Address","visible":true},{"field":"Masked","visible":true},{"field":"ImportKey","visible":true},{"field":"WorkflowFlag","visible":true}]}`}}
		if rec := request(http.MethodPost, "/list-settings/save", prefs); rec.Code != http.StatusSeeOther {
			t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
		}
		page := request(http.MethodGet, "", nil).Body.String()
		if !strings.Contains(page, "master-manager") || strings.Contains(page, "master-other") ||
			strings.Contains(page, deniedRef) || strings.Contains(page, "private-") {
			t.Fatal("list must resolve only the readable reference and omit private values")
		}
		rec = request(http.MethodGet, "/excel", nil)
		xlsx, err := excelize.OpenReader(bytes.NewReader(rec.Body.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		defer xlsx.Close()
		rows, err := xlsx.GetRows(xlsx.GetSheetName(0))
		if err != nil || len(rows) != 3 || strings.Join(rows[0], ",") != "Master,Caption" {
			t.Fatalf("export columns (%v): %v", err, rows)
		}
		for _, row := range rows {
			if text := strings.Join(row, "|"); strings.Contains(text, "private-") || strings.Contains(text, "master-other") || strings.Contains(text, deniedRef) {
				t.Fatalf("export exposed restricted value: %v", row)
			}
		}
		// A previously saved extra column cannot be restored by a stale tab.
		s.cfg.UIEnhancements = true
		s.cfg.DisableExtraListColumns = true
		s.cfg.UIExceptRoles = []string{"Operator"}
		checkBase := func() {
			t.Helper()
			body := request(http.MethodGet, "", nil).Body.String()
			if !strings.Contains(body, "data-ob-ls-before-submit") || strings.Contains(body, "data-ob-ls-fields") ||
				strings.Contains(body, "data-ob-ls-select") || strings.Contains(body, "master-manager") {
				t.Fatal("only the standard list layout controls should remain")
			}
			resp := request(http.MethodGet, "/list-settings/fields", nil)
			if resp.Code != http.StatusOK || strings.TrimSpace(resp.Body.String()) != "[]" {
				t.Fatalf("unexpected fields: %d %s", resp.Code, resp.Body.String())
			}
		}
		checkBase()
		if resp := request(http.MethodPost, "/list-settings/save", prefs); resp.Code != http.StatusSeeOther {
			t.Fatal(resp.Code)
		}
		checkBase()
		sheet, err := excelize.OpenReader(bytes.NewReader(request(http.MethodGet, "/excel", nil).Body.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		defer sheet.Close()
		baseRows, err := sheet.GetRows(sheet.GetSheetName(0))
		if err != nil || len(baseRows) == 0 || strings.Join(baseRows[0], ",") != "Caption" {
			t.Fatalf("base columns: %v %v", err, baseRows)
		}
		user.Roles = append(user.Roles, &auth.Role{Name: "Operator"})
		if !strings.Contains(request(http.MethodGet, "", nil).Body.String(), "data-ob-ls-fields") ||
			!strings.Contains(request(http.MethodGet, "/list-settings/fields", nil).Body.String(), "Master") {
			t.Fatal("excepted role must retain its picker")
		}
	})
}

// «Настройка списка» документа за пользователем: порядок, видимость и ширины
// колонок сохраняются POST'ом формы настройки (или fetch из шапки) и
// применяются к его списку, другой пользователь видит стандартный список,
// «Стандартные настройки» возвращают его. Всё — через роутер, как в браузере.
func TestListSettingsPerUserThroughHTTP(t *testing.T) {
	entity := &metadata.Entity{Name: "Заказ", Kind: metadata.KindDocument, Fields: []metadata.Field{
		{Name: "Клиент", Type: metadata.FieldTypeString},
		{Name: "Сумма", Type: metadata.FieldTypeNumber},
		{Name: "Комментарий", Type: metadata.FieldTypeString},
	}}
	s, ctx := newSubmitTestServer(t, []*metadata.Entity{entity})
	if err := s.store.Upsert(ctx, "Заказ", uuid.New(), map[string]any{"Клиент": "Ромашка", "Сумма": 100, "Комментарий": "срочно"}, entity); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	s.Mount(router)
	user := func(login string) *auth.User {
		return &auth.User{Login: login, Roles: []*auth.Role{{Name: "Менеджер", Permissions: auth.Permission{
			Documents: map[string][]string{"Заказ": {"read"}},
		}}}}
	}
	do := func(method, path string, form url.Values, u *auth.User, header map[string]string) *httptest.ResponseRecorder {
		var req *http.Request
		if form != nil {
			req = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		} else {
			req = httptest.NewRequest(method, path, nil)
		}
		for k, v := range header {
			req.Header.Set(k, v)
		}
		req = req.WithContext(auth.ContextWithUser(req.Context(), u))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	list := func(u *auth.User) (heads []string, widths map[string]string, cells int, doc *html.Node) {
		rec := do(http.MethodGet, "/ui/document/заказ", nil, u, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET list: %d %.400s", rec.Code, rec.Body.String())
		}
		doc, err := html.Parse(strings.NewReader(rec.Body.String()))
		if err != nil {
			t.Fatal(err)
		}
		widths = map[string]string{}
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if n.Type == html.ElementNode {
				if f, ok := managedHTMLAttr(n, "data-ob-ls-field"); ok && n.Data == "th" {
					heads = append(heads, f)
				}
				if f, ok := managedHTMLAttr(n, "data-ob-ls-col"); ok && n.Data == "col" {
					widths[f], _ = managedHTMLAttr(n, "style")
				}
				if n.Data == "tr" {
					if _, ok := managedHTMLAttr(n, "data-ob-list-row"); ok {
						for c := n.FirstChild; c != nil; c = c.NextSibling {
							if c.Type == html.ElementNode && c.Data == "td" {
								cells++
							}
						}
					}
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
		return heads, widths, cells, doc
	}

	anna, igor := user("anna"), user("igor")
	defHeads, defWidths, defCells, _ := list(anna)
	if strings.Join(defHeads, ",") != "Клиент,Сумма,Комментарий" || len(defWidths) != 0 {
		t.Fatalf("default list: heads=%v widths=%v", defHeads, defWidths)
	}

	// Форма «Настройка списка»: Комментарий первым, Клиент шириной 220, Сумма скрыта.
	rec := do(http.MethodPost, "/ui/document/заказ/list-settings/save", url.Values{
		"__list_settings": {`{"columns":[{"field":"Комментарий","visible":true},{"field":"Клиент","visible":true,"width":220},{"field":"Сумма","visible":false},{"field":"НетТакого","visible":true}]}`},
		"__return":        {"/ui/document/заказ?q=Ром"},
	}, anna, nil)
	if loc, _ := url.QueryUnescape(rec.Header().Get("Location")); rec.Code != http.StatusSeeOther || loc != "/ui/document/заказ?q=Ром" {
		t.Fatalf("save: %d location=%q %.300s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	heads, widths, cells, doc := list(anna)
	if strings.Join(heads, ",") != "Комментарий,Клиент" {
		t.Fatalf("anna heads after save: %v", heads)
	}
	if !strings.Contains(widths["Клиент"], "width:220px") || !strings.Contains(widths["Комментарий"], "width:150px") {
		t.Fatalf("anna column widths: %v", widths)
	}
	if cells != defCells-1 {
		t.Fatalf("row cells: got %d, want %d (hidden column must leave rows too)", cells, defCells-1)
	}
	if n := elementByAttr(doc, "table", "data-ob-list-table"); n == nil {
		t.Fatal("no list table")
	} else if cls, _ := managedHTMLAttr(n, "class"); !strings.Contains(cls, "ob-list-fixed") {
		t.Fatalf("list table class %q: widths need fixed layout", cls)
	}

	// Другой пользователь — стандартный список.
	if heads, widths, _, _ := list(igor); strings.Join(heads, ",") != "Клиент,Сумма,Комментарий" || len(widths) != 0 {
		t.Fatalf("igor list must stay default: heads=%v widths=%v", heads, widths)
	}

	// Шапка (fetch): 204, ширина Комментария меняется, внешний __return не уводит.
	rec = do(http.MethodPost, "/ui/document/заказ/list-settings/save", url.Values{
		"__list_settings": {`{"columns":[{"field":"Комментарий","visible":true,"width":90},{"field":"Клиент","visible":true,"width":220},{"field":"Сумма","visible":false}]}`},
	}, anna, map[string]string{"X-Requested-With": "obListSettings"})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("fetch save: %d", rec.Code)
	}
	if _, widths, _, _ := list(anna); !strings.Contains(widths["Комментарий"], "width:90px") {
		t.Fatalf("width after header drag: %v", widths)
	}
	rec = do(http.MethodPost, "/ui/document/заказ/list-settings/save", url.Values{
		"__list_settings": {`{"columns":[]}`},
		"__return":        {"https://evil.example/ui/x"},
	}, igor, nil)
	if loc, _ := url.PathUnescape(rec.Header().Get("Location")); rec.Code != http.StatusSeeOther || loc != "/ui/document/заказ" {
		t.Fatalf("external __return: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := do(http.MethodPost, "/ui/document/заказ/list-settings/save", url.Values{"__list_settings": {"{"}}, anna, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("broken JSON: %d", rec.Code)
	}

	// «Стандартные настройки».
	rec = do(http.MethodPost, "/ui/document/заказ/list-settings/reset", url.Values{"__return": {"/ui/document/заказ"}}, anna, nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("reset: %d", rec.Code)
	}
	if heads, widths, _, _ := list(anna); strings.Join(heads, ",") != "Клиент,Сумма,Комментарий" || len(widths) != 0 {
		t.Fatalf("after reset: heads=%v widths=%v", heads, widths)
	}
}

// Новые реквизиты после сохранения настройки появляются в конце видимыми,
// удалённые — пропадают; нельзя скрыть все колонки.
func TestListSettingsColumnsCanonical(t *testing.T) {
	entity := &metadata.Entity{Name: "Заказ", Kind: metadata.KindDocument, Fields: []metadata.Field{
		{Name: "А", Type: metadata.FieldTypeString},
		{Name: "Б", Type: metadata.FieldTypeString},
		{Name: "В", Type: metadata.FieldTypeString},
	}}
	st := &ListUserSettings{Columns: []ListColumnSetting{{Field: "б", Visible: true, Width: 10}, {Field: "Старое", Visible: true}, {Field: "А", Visible: false, Width: 5000}}}
	cols := listSettingsColumns(entity, st)
	var got []string
	for _, c := range cols {
		got = append(got, c.Field.Name)
	}
	if strings.Join(got, ",") != "Б,А,В" || cols[0].Width != listColumnMinWidth || cols[1].Width != listColumnMaxWidth || !cols[2].Visible || cols[1].Visible {
		t.Fatalf("canonical columns: %v %+v", got, cols)
	}
	none := &ListUserSettings{Columns: []ListColumnSetting{{Field: "А"}, {Field: "Б"}, {Field: "В"}}}
	if vis := visibleListColumns(listSettingsColumns(entity, none)); len(vis) != 1 || vis[0].Field.Name != "А" {
		t.Fatalf("all hidden must keep the first column: %+v", vis)
	}
}

func elementByAttr(n *html.Node, tag, attr string) *html.Node {
	if n.Type == html.ElementNode && n.Data == tag {
		if _, ok := managedHTMLAttr(n, attr); ok {
			return n
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if f := elementByAttr(c, tag, attr); f != nil {
			return f
		}
	}
	return nil
}

func TestListToolbarFiltersAndSettingsHTTP(t *testing.T) {
	entity := &metadata.Entity{Name: "Заявки", Kind: metadata.KindDocument, Fields: []metadata.Field{
		{Name: "Тема", Type: metadata.FieldTypeString},
	}}
	s, ctx := newSubmitTestServer(t, []*metadata.Entity{entity})
	if err := s.store.Upsert(ctx, entity.Name, uuid.New(), map[string]any{"Тема": "Строка в списке"}, entity); err != nil {
		t.Fatal(err)
	}
	s.cfg.UIExceptRoles = []string{"ОператорКЦ", "ОператорМессенджера"}
	router := chi.NewRouter()
	s.Mount(router)
	for _, tc := range []struct {
		name   string
		legacy bool
	}{
		{"ОТКРуководитель", false},
		{"ОператорКЦ", true},
		{"ОператорМессенджера", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &auth.User{Login: "reader", Roles: []*auth.Role{{Name: tc.name, Permissions: auth.Permission{
				Documents: map[string][]string{entity.Name: {"read"}},
			}}}}
			req := httptest.NewRequest(http.MethodGet, "/ui/document/заявки", nil)
			req = req.WithContext(auth.ContextWithUser(req.Context(), u))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			body := rec.Body.String()
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, body)
			}
			hasRowAction := strings.Contains(body, ">Открыть</a>")
			if hasRowAction != tc.legacy {
				t.Fatalf("row shortcut = %t, want the unchanged legacy renderer only", hasRowAction)
			}
			if !strings.Contains(body, "data-ob-list-row") {
				t.Fatal("keyboard and mouse row activation lost")
			}
			hasActions := strings.Contains(body, `id="list-actions-btn"`)
			hasScrollPanel := strings.Contains(body, `class="ob-list-settings-scroll"`)
			hasFilterIcon := strings.Contains(body, "btn-command btn-list-cell-filter") && strings.Contains(body, "btn-command btn-list-clear-filter")
			if hasActions != tc.legacy || hasScrollPanel == tc.legacy || hasFilterIcon == tc.legacy {
				t.Fatalf("unexpected toolbar: old actions=%t, scroll panel=%t, filter icons=%t", hasActions, hasScrollPanel, hasFilterIcon)
			}
			if strings.Count(body, "data-ob-cell-filter disabled") != 1 || strings.Count(body, "data-ob-cell-filter-clear") != 1 {
				t.Fatal("filter controls missing or duplicated")
			}
		})
	}
}
