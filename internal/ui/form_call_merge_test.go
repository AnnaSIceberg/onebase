package ui

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
)

func TestOperatorCallCloseReconcilesConcurrentEdits(t *testing.T) {
	for _, tc := range []struct {
		name            string
		mode            string
		concurrentEdit  bool
		disjointEdit    bool
		sameEdit        bool
		changedTable    bool
		concurrentTable bool
		tableOnly       bool
		wrongProof      bool
		leaveOpen       bool
		loadedReceipt   bool
		receiptOnly     bool
		derivedReceipt  bool
		operatorEdit    string
	}{
		{name: "save", mode: "save"},
		{name: "save with cancelled close then service update", mode: "save", leaveOpen: true},
		{name: "close handler writes", mode: "discard"},
		{name: "save with loaded receipt then service update", mode: "save", loadedReceipt: true},
		{name: "discard with loaded receipt then service update", mode: "discard", loadedReceipt: true},
		{name: "programmatic close with only a receipt write", mode: "discard", loadedReceipt: true, receiptOnly: true},
		{name: "competing business edit", mode: "save", concurrentEdit: true},
		{name: "receipt recalculates derived fields", mode: "save", derivedReceipt: true},
		{name: "second operator saves a different field before receipt", mode: "save", operatorEdit: "Реклама", disjointEdit: true},
		{name: "second operator saves the same field before receipt", mode: "save", operatorEdit: "Комментарий", concurrentEdit: true},
		{name: "receipt and disjoint edit through OK", mode: "save", disjointEdit: true},
		{name: "receipt and disjoint edit through close handler", mode: "discard", disjointEdit: true},
		{name: "identical edit in both tabs", mode: "save", sameEdit: true},
		{name: "competing table part", mode: "save", concurrentTable: true, changedTable: true},
		{name: "untouched table and competing background insert", mode: "save", concurrentTable: true},
		{name: "table part without header change", mode: "save", concurrentTable: true, tableOnly: true, changedTable: true},
		{name: "close handler with table part without header change", mode: "discard", concurrentTable: true, tableOnly: true, changedTable: true},
		{name: "unverified opening", mode: "save", wrongProof: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entity := &metadata.Entity{
				Name: "А_Звонок", Kind: metadata.KindDocument,
				TableParts: []metadata.TablePart{{Name: "ЛогПрослушки", Fields: []metadata.Field{{Name: "ИмяФайла", Type: metadata.FieldTypeString}}}},
				Fields: []metadata.Field{
					{Name: "Комментарий", Type: metadata.FieldTypeString},
					{Name: "Реклама", Type: metadata.FieldTypeString},
					{Name: "Дата", Type: metadata.FieldTypeDate},
					{Name: "ОператорЕДС", Type: metadata.FieldTypeString},
					{Name: "Представление", Type: metadata.FieldTypeString},
					{Name: "КороткийНомер", Type: metadata.FieldTypeBool},
					{Name: "ЛинияВнеОтчетаРекламы", Type: metadata.FieldTypeBool},
					{Name: "ИдЗаписи", Type: metadata.FieldTypeString},
					{Name: "ПереведёнНа", Type: metadata.FieldTypeString},
					{Name: "ИдКанала", Type: metadata.FieldTypeString},
					{Name: "СтадияЗавершения", Type: metadata.FieldTypeString},
					{Name: "ПричинаЗавершения", Type: metadata.FieldTypeString},
					{Name: "НомерВ1С", Type: metadata.FieldTypeString},
					{Name: "Блокировка", Type: metadata.FieldTypeBool},
				},
			}
			entity.Forms = []*metadata.FormModule{{
				Name: "Object", Kind: "object", EntityName: entity.Name, LayoutKind: metadata.FormLayoutManaged,
				Elements: []*metadata.FormElement{
					{Kind: metadata.FormElementField, Name: "Comment", DataPath: "Объект.Комментарий"},
					{Kind: metadata.FormElementField, Name: "Ad", DataPath: "Объект.Реклама"},
					{Kind: metadata.FormElementTablePart, Name: "Log", DataPath: "Объект.ЛогПрослушки", NoGrid: true,
						Columns: []*metadata.FormElement{{Kind: metadata.FormElementColumn, Name: "File", DataPath: "Объект.ЛогПрослушки.ИмяФайла"}}},
					{Kind: metadata.FormElementField, Name: "Export", DataPath: "Объект.НомерВ1С", ReadOnly: true},
				},
				Handlers:   map[metadata.FormEventType]string{metadata.FormEventBeforeClose: "ПроверитьЗакрытие"},
				ProgramAST: mustParse(t, "Процедура ПроверитьЗакрытие(Отказ)\nОбъект.Блокировка = Истина;\nОбъект.Записать();\nКонецПроцедуры"),
			}}
			if tc.leaveOpen {
				entity.Forms[0].ProgramAST = mustParse(t, "Процедура ПроверитьЗакрытие(Отказ)\nОтказ = Истина;\nКонецПроцедуры")
			}

			if tc.loadedReceipt {
				entity.Forms[0].ProgramAST = mustParse(t, `Процедура ПроверитьЗакрытие(Отказ)
Объект.Записать();
Звонок = Объект.Ссылка.ПолучитьОбъект();
Звонок.НомерВ1С = "Квитанция из закрытия";
Звонок.Записать();
Отказ = Истина;
КонецПроцедуры`)
			}

			if tc.receiptOnly {
				entity.Forms[0].ProgramAST = mustParse(t, `Процедура ПроверитьЗакрытие(Отказ)
Звонок = Объект.Ссылка.ПолучитьОбъект();
Звонок.НомерВ1С = "Квитанция из закрытия";
Звонок.Записать();
КонецПроцедуры`)
			}

			srv, ctx := newSubmitTestServer(t, []*metadata.Entity{entity})
			id := uuid.New()
			first := map[string]any{"Комментарий": "Исходный", "Реклама": "Начальная", "НомерВ1С": "старый"}
			if tc.derivedReceipt {
				first["Дата"] = "2026-12-09T15:41:21.859407+00:00"
			}
			if err := srv.store.Upsert(ctx, entity.Name, id, first, entity); err != nil {
				t.Fatal(err)
			}

			operator := &auth.User{ID: uuid.NewString(), Login: "test-call-operator",
				Roles: []*auth.Role{{Name: "ОператорКЦ", Permissions: auth.Permission{
					Documents: map[string][]string{entity.Name: {"read", "write"}},
				}}},
			}
			if tc.disjointEdit {
				operator.Roles = append(operator.Roles, &auth.Role{Name: "ОператорМессенджера"})
			}
			router := chi.NewRouter()
			srv.Mount(router)
			request := func(method, path, body string) *http.Request {
				req := httptest.NewRequest(method, path, strings.NewReader(body))
				req.AddCookie(&http.Cookie{Name: "onebase_session", Value: "test-session"})
				return req.WithContext(auth.ContextWithUser(req.Context(), operator))
			}
			base := "/ui/document/" + entity.Name
			opened := httptest.NewRecorder()
			router.ServeHTTP(opened, request(http.MethodGet, base+"/"+id.String(), ""))
			proof := regexp.MustCompile(`name="_ob_call_business" value="([^"]+)"`).FindStringSubmatch(opened.Body.String())
			if opened.Code != http.StatusOK || len(proof) != 2 {
				t.Fatalf("call card did not render opening proof: status %d", opened.Code)
			}
			row, err := srv.store.GetByID(ctx, entity.Name, id, entity)
			if err != nil {
				t.Fatal(err)
			}
			oldVersion := persistedEntityVersion(row)
			digest, ok := srv.storedCallDigest(ctx, entity, id, row)
			if !ok || !strings.HasPrefix(proof[1], callFieldProofPrefix) || strings.Contains(proof[1], digest) {
				t.Fatal("opening proof must not expose the unkeyed record digest")
			}
			if tc.operatorEdit != "" {
				other := &auth.User{ID: uuid.NewString(), Login: "second-call-operator", Roles: operator.Roles}
				otherRequest := func(method, path, body string) *http.Request {
					req := httptest.NewRequest(method, path, strings.NewReader(body))
					req.AddCookie(&http.Cookie{Name: "onebase_session", Value: "second-session"})
					return req.WithContext(auth.ContextWithUser(req.Context(), other))
				}
				path := base + "/" + id.String()
				otherOpened := httptest.NewRecorder()
				router.ServeHTTP(otherOpened, otherRequest(http.MethodGet, path, ""))
				otherProof := regexp.MustCompile(`name="_ob_call_business" value="([^"]+)"`).FindStringSubmatch(otherOpened.Body.String())
				if otherOpened.Code != http.StatusOK || len(otherProof) != 2 || otherProof[1] == proof[1] {
					t.Fatalf("second operator did not receive an independent opening proof: HTTP %d", otherOpened.Code)
				}
				input := url.Values{
					"_version":         {strconv.FormatInt(oldVersion, 10)},
					callFormProofField: {otherProof[1]},
					"Комментарий":      {"Исходный"},
					"Реклама":          {"Начальная"},
				}
				edit := "Чужая правка"
				if tc.disjointEdit {
					edit = "Из Проверки заказа"
				}
				input.Set(tc.operatorEdit, edit)
				req := otherRequest(http.MethodPost, path, input.Encode())
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				saved := httptest.NewRecorder()
				router.ServeHTTP(saved, req)
				if saved.Code != http.StatusSeeOther {
					t.Fatalf("second operator save: HTTP %d", saved.Code)
				}
			}
			second := map[string]any{
				"Комментарий": "Исходный", "Реклама": "Начальная", "НомерВ1С": "подтверждённый", "ИдЗаписи": "recording",
				"ПереведёнНа": "test-transfer-target", "ИдКанала": "transferred-channel",
				"СтадияЗавершения": "operator", "ПричинаЗавершения": "NORMAL_CLEARING",
			}
			if tc.concurrentEdit {
				second["Комментарий"] = "Чужая правка"
			}
			if tc.disjointEdit {
				second["Реклама"] = "Из Проверки заказа"
			}
			if tc.sameEdit {
				second["Комментарий"] = "Правка оператора"
			}
			if tc.derivedReceipt {
				second["Дата"] = "2026-12-09T15:41:21Z"
				second["ОператорЕДС"] = ""
				second["Представление"] = "ОБ1 от 09.12.2026 18:41:21"
				second["КороткийНомер"] = true
				second["ЛинияВнеОтчетаРекламы"] = false
			}
			if tc.tableOnly {
				second = first
			} else if err := srv.store.Upsert(ctx, entity.Name, id, second, entity); err != nil {
				t.Fatal(err)
			}

			if tc.concurrentTable {
				table := entity.TableParts[0]
				if err := srv.store.UpsertTablePartRows(ctx, entity.Name, table.Name, id,
					[]map[string]any{{"ИмяФайла": "new-audit-entry"}}, table); err != nil {
					t.Fatal(err)
				}
			}
			if tc.tableOnly {
				version, exists, err := srv.store.EntityVersionExists(ctx, entity.Name, id)
				if err != nil || !exists || version != oldVersion {
					t.Fatalf("table part test changed the header: version=%d, err=%v", version, err)
				}
			}
			body := closeIntentBody(uuid.NewString(), "close", "")
			body.Set("_id", id.String())
			body.Set("_version", strconv.FormatInt(oldVersion, 10))
			body.Set("_close_mode", tc.mode)
			if tc.receiptOnly {
				body.Set("_close_reason", "programmatic")
			}
			body.Set(callFormProofField, proof[1])
			if tc.wrongProof {
				body.Set(callFormProofField, strings.Repeat("0", 64))
			}
			body.Set("Комментарий", "Правка оператора")
			body.Set("НомерВ1С", "старый")
			body.Set("Реклама", "Начальная")
			if tc.changedTable {
				body.Set("tp.ЛогПрослушки.0.ИмяФайла", "row from the browser")
			}
			ensureEntityCloseIntentSchema(entity, body)
			req := request(http.MethodPost, base+"/form-close-intent", body.Encode())
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			setEntityCloseIntentHeaders(req, body)
			closeResponse := httptest.NewRecorder()
			router.ServeHTTP(closeResponse, req)
			result := decodeCloseIntentResponse(t, closeResponse)
			if tc.leaveOpen || tc.loadedReceipt {
				if tc.loadedReceipt {
					saved, err := srv.store.GetByID(ctx, entity.Name, id, entity)
					if err != nil || saved["НомерВ1С"] != "Квитанция из закрытия" {
						t.Fatalf("no receipt applied: receipt=%v error=%v handler=%s", saved["НомерВ1С"], err, result.Error)
					}
					if result.Version != persistedEntityVersion(saved) {
						t.Fatalf("response version %d differs from persisted version %d", result.Version, persistedEntityVersion(saved))
					}
				}
				if closeResponse.Code != http.StatusOK || result.Close == nil || result.Close.Allowed != tc.receiptOnly || !result.Close.Saved ||
					result.Version <= oldVersion || !strings.HasPrefix(result.CallFormBusinessProof, callFieldProofPrefix) {
					t.Fatalf("the open card must receive proof of its saved version: status=%d saved=%t version=%d proof=%t",
						closeResponse.Code, result.Close != nil && result.Close.Saved, result.Version, result.CallFormBusinessProof != "")
				}
				if tc.loadedReceipt {
					second["НомерВ1С"] = "Квитанция из закрытия"
				}
				if !tc.receiptOnly {
					second["Комментарий"] = "Правка оператора"
				}
				second["ИдЗаписи"] = "later recording"
				if err := srv.store.Upsert(ctx, entity.Name, id, second, entity); err != nil {
					t.Fatal(err)
				}
				body.Set("_close_intent_id", uuid.NewString())
				if tc.receiptOnly {
					body.Set("_close_mode", "save")
					body.Set("_close_reason", "cross")
				}
				body.Set("_version", strconv.FormatInt(result.Version, 10))
				body.Set(callFormProofField, result.CallFormBusinessProof)
				body.Set("Комментарий", "Вторая правка")
				req = request(http.MethodPost, base+"/form-close-intent", body.Encode())
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				setEntityCloseIntentHeaders(req, body)
				closeResponse = httptest.NewRecorder()
				router.ServeHTTP(closeResponse, req)
				result = decodeCloseIntentResponse(t, closeResponse)
				if closeResponse.Code != http.StatusOK || result.Close == nil || !result.Close.Saved {
					t.Fatalf("retry after a service write failed: HTTP%d %s", closeResponse.Code, result.Error)
				}
				final, err := srv.store.GetByID(ctx, entity.Name, id, entity)
				if err != nil || final["Комментарий"] != "Вторая правка" || final["ИдЗаписи"] != "later recording" || final["НомерВ1С"] != second["НомерВ1С"] {
					t.Fatalf("retry did not preserve the operator edit and recording: %v", err)
				}
				return
			}

			expectedComment := "Правка оператора"
			if tc.concurrentEdit || tc.changedTable || tc.wrongProof {
				status := http.StatusConflict
				if tc.mode == "discard" {
					// An exception in ПередЗакрытием is returned in the close result.
					status = http.StatusOK
				}
				if closeResponse.Code != status || result.Close == nil || result.Close.Allowed || result.Close.Saved ||
					!strings.Contains(result.Error, "изменён другим пользователем") {
					t.Fatalf("unsafe rebase accepted: status=%d, result=%+v", closeResponse.Code, result)
				}
				expectedComment = second["Комментарий"].(string)
			} else if closeResponse.Code != http.StatusOK || result.Close == nil || !result.Close.Allowed || !result.Close.Saved {
				t.Fatalf("call did not save and close: status=%d, result=%+v", closeResponse.Code, result)
			}
			row, err = srv.store.GetByID(ctx, entity.Name, id, entity)
			if err != nil || row["Комментарий"] != expectedComment || row["Реклама"] != second["Реклама"] || row["НомерВ1С"] != second["НомерВ1С"] || !tc.tableOnly && row["ИдЗаписи"] != second["ИдЗаписи"] {
				t.Fatalf("durable call state: %v, err=%v", row, err)
			}
			if !tc.tableOnly {
				for _, field := range []string{"ПереведёнНа", "ИдКанала", "СтадияЗавершения", "ПричинаЗавершения"} {
					if row[field] != second[field] {
						t.Fatalf("Callista field %s was lost", field)
					}
				}
			}

			if tc.concurrentTable {
				table := entity.TableParts[0]
				rows, err := srv.store.GetTablePartRows(ctx, entity.Name, table.Name, id, table)
				if err != nil || len(rows) != 1 || rows[0]["ИмяФайла"] != "new-audit-entry" {
					t.Fatalf("table part edit was not preserved: %v, err=%v", rows, err)
				}
			}
		})
	}
}

func TestOperatorBidCloseAfterBackgroundReceipt(t *testing.T) {
	receiptFields := []string{
		"НомерВ1С", "СсылкаВ1С", "ОшибкаВыгрузкиВ1С", "ИтогПриёмаВ1С",
		"ИдЗаданияПриёмаВ1С", "ИдПопыткиПриёмаВ1С",
	}
	for _, tc := range []struct {
		name      string
		failed    bool
		business  bool
		newerTask bool
	}{
		{name: "successful receipt"},
		{name: "failed receipt", failed: true},
		{name: "real edit in a second tab", business: true},
		{name: "stale tab preserves a newer attempt", newerTask: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entity := &metadata.Entity{Name: "А_Заявка", Kind: metadata.KindDocument,
				Fields: []metadata.Field{{Name: "Комментарий", Type: metadata.FieldTypeString}},
			}
			for _, name := range receiptFields {
				entity.Fields = append(entity.Fields, metadata.Field{Name: name, Type: metadata.FieldTypeString})
			}
			entity.Forms = []*metadata.FormModule{{
				Name: "Object", Kind: "object", EntityName: entity.Name, LayoutKind: metadata.FormLayoutManaged,
				Elements: []*metadata.FormElement{
					{Kind: metadata.FormElementField, Name: "Comment", DataPath: "Объект.Комментарий"},
					{Kind: metadata.FormElementField, Name: "Export", DataPath: "Объект.НомерВ1С", ReadOnly: true},
				},
			}}
			srv, ctx := newSubmitTestServer(t, []*metadata.Entity{entity})
			id := uuid.New()
			first := map[string]any{"Комментарий": "Записано оператором", "ИдЗаданияПриёмаВ1С": "old-job", "ИдПопыткиПриёмаВ1С": "old-attempt"}
			if err := srv.store.Upsert(ctx, entity.Name, id, first, entity); err != nil {
				t.Fatal(err)
			}
			version, exists, err := srv.store.EntityVersionExists(ctx, entity.Name, id)
			if err != nil || !exists {
				t.Fatalf("opening revision: %d, %v", version, err)
			}
			operator := &auth.User{ID: uuid.NewString(), Login: "receipt-operator",
				Roles: []*auth.Role{{Name: "ОператорКЦ", Permissions: auth.Permission{
					Documents: map[string][]string{entity.Name: {"read", "write"}},
				}}},
			}
			router := chi.NewRouter()
			srv.Mount(router)
			request := func(method, path, body string) *http.Request {
				req := httptest.NewRequest(method, path, strings.NewReader(body))
				req.AddCookie(&http.Cookie{Name: "onebase_session", Value: "test-session"})
				return req.WithContext(auth.ContextWithUser(req.Context(), operator))
			}
			base := "/ui/document/" + entity.Name
			opened := httptest.NewRecorder()
			router.ServeHTTP(opened, request(http.MethodGet, base+"/"+id.String(), ""))
			proof := regexp.MustCompile("name=\"_ob_call_business\" value=\"([a-f0-9]{64})\"").FindStringSubmatch(opened.Body.String())
			if opened.Code != http.StatusOK || len(proof) != 2 {
				t.Fatalf("application did not render a business proof: HTTP %d", opened.Code)
			}

			receipt := map[string]any{"Комментарий": first["Комментарий"],
				"НомерВ1С": "confirmed", "СсылкаВ1С": "external-id",
				"ОшибкаВыгрузкиВ1С": "", "ИтогПриёмаВ1С": "accepted",
				"ИдЗаданияПриёмаВ1С": "", "ИдПопыткиПриёмаВ1С": "",
			}
			if tc.failed {
				receipt["НомерВ1С"], receipt["СсылкаВ1С"] = "", ""
				receipt["ОшибкаВыгрузкиВ1С"], receipt["ИтогПриёмаВ1С"] = "mock error", "rejected"
			}
			if tc.business {
				receipt["Комментарий"] = "Правка во второй вкладке"
			}
			if tc.newerTask {
				receipt["ИдЗаданияПриёмаВ1С"], receipt["ИдПопыткиПриёмаВ1С"] = "new-job", "new-attempt"
			}
			if err := srv.store.Upsert(ctx, entity.Name, id, receipt, entity); err != nil {
				t.Fatal(err)
			}

			body := closeIntentBody(uuid.NewString(), "close", "")
			body.Set("_id", id.String())
			body.Set("_version", strconv.FormatInt(version, 10))
			body.Set("_close_mode", "save")
			body.Set(callFormProofField, proof[1])
			body.Set("Комментарий", "Несохранённая правка оператора")
			body.Set("НомерВ1С", "stale browser value")
			body.Set("ИдПопыткиПриёмаВ1С", "old-attempt")
			ensureEntityCloseIntentSchema(entity, body)
			close := func() *httptest.ResponseRecorder {
				req := request(http.MethodPost, base+"/form-close-intent", body.Encode())
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				setEntityCloseIntentHeaders(req, body)
				res := httptest.NewRecorder()
				router.ServeHTTP(res, req)
				return res
			}
			response := close()
			result := decodeCloseIntentResponse(t, response)
			if tc.business {
				if response.Code != http.StatusConflict || result.Close == nil || result.Close.Allowed || result.Close.Saved {
					t.Fatalf("competing edit accepted: HTTP %d, %s", response.Code, result.Error)
				}
			} else {
				if response.Code != http.StatusOK || result.Close == nil || !result.Close.Allowed || !result.Close.Saved {
					t.Fatalf("receipt-only update prevented close: HTTP %d, %s", response.Code, result.Error)
				}
				repeat := close()
				replay := decodeCloseIntentResponse(t, repeat)
				if repeat.Code != http.StatusOK || !replay.OK || replay.Close == nil ||
					!replay.Close.Saved || replay.Close.Allowed || !replay.Close.Reload {
					t.Fatalf("repeated close did not confirm the save and request a reload: HTTP %d, %+v", repeat.Code, replay.Close)
				}
				if replay.Close.IntentID != result.Close.IntentID || replay.SavedID != result.SavedID || replay.Version != result.Version {
					t.Fatalf("repeated close changed the intent, saved object, or revision: %s, %s, %d",
						replay.Close.IntentID, replay.SavedID, replay.Version)
				}
				if len(replay.Values) != 0 || len(replay.TableParts) != 0 || len(replay.FormTables) != 0 {
					t.Fatal("repeated close returned cached form state")
				}
				receipt["Комментарий"] = body.Get("Комментарий")
			}
			row, err := srv.store.GetByID(ctx, entity.Name, id, entity)
			if err != nil {
				t.Fatal(err)
			}
			for name, want := range receipt {
				if row[name] != want {
					t.Errorf("%s = %v, want %v", name, row[name], want)
				}
			}
			wantVersion := version + 1
			if !tc.business {
				wantVersion++
			}
			if persistedEntityVersion(row) != wantVersion {
				t.Errorf("revision = %d, want %d", persistedEntityVersion(row), wantVersion)
			}
		})
	}
}
