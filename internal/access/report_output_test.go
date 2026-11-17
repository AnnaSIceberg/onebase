package access_test

import (
	"context"
	"strings"
	"testing"

	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
)

func TestReportOutputDiscloseAndCardPoliciesStaySeparate(t *testing.T) {
	meta := &metadata.Entity{Name: "Source", Kind: metadata.KindCatalog, Presentation: []string{"Label"}, Fields: []metadata.Field{
		{Name: "Phone", Type: metadata.FieldTypeString, PII: true},
		{Name: "House", Type: metadata.FieldTypeString, ReportPII: true},
		{Name: "Label", Type: metadata.FieldTypeString},
		{Name: "Amount", Type: metadata.FieldTypeNumber},
	}}
	lookup := func(_, _ string) *metadata.Entity { return meta }
	reader := &auth.User{Roles: []*auth.Role{{Permissions: auth.Permission{Catalogs: map[string][]string{meta.Name: {"read", "disclose"}}}}}}
	res, err := query.Compile("ВЫБРАТЬ Phone, House, Amount ИЗ Справочник.Source ГДЕ Phone = &Phone", query.CompileOpts{Entities: []*metadata.Entity{meta}, Params: map[string]any{"Phone": "SYNTHETIC_PRIVATE"}})
	if err != nil {
		t.Fatal(err)
	}
	if ordinary := access.QueryMaskPlanFor(reader, res, lookup); ordinary.Denied != "" {
		t.Fatal("ordinary disclosed-field search changed", ordinary.Denied)
	}
	if report := access.ReportOutputQueryMaskPlan(reader, res, lookup); report.Denied == "" {
		t.Fatal("disclose bypassed mandatory report predicate denial")
	}
	for _, user := range []*auth.User{{IsAdmin: true}, reader} {
		ordinary := access.FieldDecisions(user, "catalog", meta.Name, meta)
		if ordinary["House"].Masked() {
			t.Fatal("report_pii altered ordinary card rights")
		}
		decisions := access.ReportOutputFieldDecisions(user, "catalog", meta.Name, meta)
		for _, field := range []string{"Phone", "House", "Label"} {
			if !decisions[field].Hidden() {
				t.Fatal("report field not hidden", field)
			}
		}
	}
	ordinaryCtx := context.Background()
	if access.IsReportOutput(ordinaryCtx) || !access.IsReportOutput(access.WithReportOutput(ordinaryCtx)) {
		t.Fatal("report policy context leaked into an ordinary context")
	}
}

func TestReportOutputEmptyUnknownSourceFailsClosed(t *testing.T) {
	result := query.Result{Sources: []query.SourceRef{{}}}
	if access.ReportOutputQueryMaskPlan(&auth.User{IsAdmin: true}, result, nil).Denied == "" || access.QueryMaskPlanFor(nil, result, nil).Denied == "" {
		t.Fatal("empty source name turned unresolved metadata into an allowed plan")
	}
}

func TestReportOutputPolicyMandatoryForEveryRole(t *testing.T) {
	meta := &metadata.Entity{Name: "Protected", Kind: metadata.KindCatalog, Presentation: []string{"Label"}, Fields: []metadata.Field{
		{Name: "Phone", Type: metadata.FieldTypeString, PII: true}, {Name: "Label", Type: metadata.FieldTypeString}, {Name: "Amount", Type: metadata.FieldTypeNumber},
	}}
	lookup := func(_, _ string) *metadata.Entity { return meta }
	for _, user := range []*auth.User{nil, {IsAdmin: true}, {Roles: []*auth.Role{{Permissions: auth.Permission{
		Catalogs: map[string][]string{meta.Name: {"read", "disclose"}}, FieldAccess: auth.FieldAccess{Catalogs: map[string]auth.FieldPolicies{meta.Name: {"Phone": {Read: "full"}}}},
	}}}}} {
		compile := func(text string) query.Result {
			result, err := query.Compile(text, query.CompileOpts{Entities: []*metadata.Entity{meta}})
			if err != nil {
				t.Fatal(err)
			}
			return result
		}
		result := compile("ВЫБРАТЬ Phone КАК Contact, Label КАК Title, Amount ИЗ Справочник.Protected")
		rows := []map[string]any{{"contact": "79990009987", "title": "HOUSE_987 FLAT_654", "amount": 12345}}
		plan := access.ReportOutputQueryMaskPlan(user, result, lookup)
		if err := plan.Apply(rows); err != nil {
			t.Fatal(err)
		}
		if rows[0]["contact"] != nil || rows[0]["title"] != nil || rows[0]["amount"] != 12345 {
			t.Fatalf("output: %#v", rows)
		}
		// Отказ — только когда защищённое значение доходит до колонки
		// результата, где маска его не закроет.
		for _, text := range []string{
			"ВЫБРАТЬ Amount ИЗ Справочник.Protected ГДЕ Phone = &Secret",
			"ВЫБРАТЬ Amount ИЗ Справочник.Protected ГДЕ ПОДСТРОКА(Phone, 1, 3) В (&A, &B)",
			"ВЫБРАТЬ Т.N КАК N ИЗ (ВЫБРАТЬ P.Amount КАК N ИЗ Справочник.Protected КАК P ГДЕ &Secret = P.Phone) КАК Т",
			"ВЫБРАТЬ МАКСИМУМ(Phone) КАК V ИЗ Справочник.Protected",
			"ВЫБРАТЬ ПОДСТРОКА(Phone, 1, 3) КАК V ИЗ Справочник.Protected",
			"ВЫБРАТЬ Phone ИЗ Справочник.Protected ОБЪЕДИНИТЬ ВСЕ ВЫБРАТЬ Label ИЗ Справочник.Protected",
			"ВЫБРАТЬ Amount ИЗ Справочник.Protected ОБЪЕДИНИТЬ ВСЕ ВЫБРАТЬ Phone ИЗ Справочник.Protected",
			"ВЫБРАТЬ Т.Тел КАК X ИЗ (ВЫБРАТЬ P.Phone КАК Тел ИЗ Справочник.Protected КАК P) КАК Т",
			"ВЫБРАТЬ Т.Y КАК X ИЗ (ВЫБРАТЬ Т2.Тел КАК Y ИЗ (ВЫБРАТЬ P.Phone КАК Тел ИЗ Справочник.Protected КАК P) КАК Т2) КАК Т",
			"ВЫБРАТЬ ВЫБОР КОГДА Т.Amount > 0 ТОГДА Т.Тел ИНАЧЕ \"\" КОНЕЦ КАК X ИЗ (ВЫБРАТЬ P.Phone КАК Тел, P.Amount КАК Amount ИЗ Справочник.Protected КАК P) КАК Т",
			"ВЫБРАТЬ * ИЗ (ВЫБРАТЬ P.Phone КАК Тел ИЗ Справочник.Protected КАК P) КАК Т",
			"ВЫБРАТЬ (ВЫБРАТЬ МАКСИМУМ(P2.Phone) ИЗ Справочник.Protected КАК P2) КАК X, P.Amount ИЗ Справочник.Protected КАК P",
			// Представление сущности с ПДн скрыто всегда: в несопоставимом
			// запросе и в выражении его маска не закроет.
			"ВЫБРАТЬ Label ИЗ Справочник.Protected ОБЪЕДИНИТЬ ВСЕ ВЫБРАТЬ Label ИЗ Справочник.Protected",
			"ВЫБРАТЬ Т.L ИЗ (ВЫБРАТЬ P.Label КАК L ИЗ Справочник.Protected КАК P) КАК Т",
			"ВЫБРАТЬ ВЫРАЗИТЬ(P.Label КАК Строка(50)) КАК X ИЗ Справочник.Protected КАК P",
		} {
			if plan := access.ReportOutputQueryMaskPlan(user, compile(text), lookup); plan.Denied == "" {
				t.Fatalf("unsafe query accepted: %s", text)
			}
		}
		// ПДн в отборе/соединении/группировке/признаке текста отчёта, подзапрос
		// и ОБЪЕДИНИТЬ над источником с ПДн без вывода ПДн — строятся (#kc1:
		// 112 из 163 отчётов cc2 отклонялись целиком). Простая колонка ПДн
		// маскируется.
		for _, text := range []string{
			"ВЫБРАТЬ Amount ИЗ Справочник.Protected ГДЕ Phone <> \"\" И (&Secret ЕСТЬ ПУСТО ИЛИ Amount = &Secret)",
			"ВЫБРАТЬ Label ИЗ Справочник.Protected УПОРЯДОЧИТЬ ПО Label",
			"ВЫБРАТЬ Amount ИЗ Справочник.Protected ОБЪЕДИНИТЬ ВСЕ ВЫБРАТЬ Amount ИЗ Справочник.Protected",
			"ВЫБРАТЬ Т.N КАК N ИЗ (ВЫБРАТЬ КОЛИЧЕСТВО(P.Phone) КАК N ИЗ Справочник.Protected КАК P СГРУППИРОВАТЬ ПО P.Phone) КАК Т",
			"ВЫБРАТЬ ВЫБОР КОГДА Т.Тел ЕСТЬ NULL ТОГДА 0 ИНАЧЕ 1 КОНЕЦ КАК Флаг, Т.Amount КАК Amount ИЗ (ВЫБРАТЬ P.Phone КАК Тел, P.Amount КАК Amount ИЗ Справочник.Protected КАК P) КАК Т",
			"ВЫБРАТЬ P.Amount ИЗ Справочник.Protected КАК P ЛЕВОЕ СОЕДИНЕНИЕ (ВЫБРАТЬ P2.Phone КАК Тел ИЗ Справочник.Protected КАК P2) КАК Т ПО Т.Тел = P.Phone",
			"ВЫБРАТЬ P.Phone КАК Contact, КОЛИЧЕСТВО(P.Amount) КАК N ИЗ Справочник.Protected КАК P СГРУППИРОВАТЬ ПО P.Phone",
		} {
			plan := access.ReportOutputQueryMaskPlan(user, compile(text), lookup)
			if plan.Denied != "" {
				t.Fatalf("report without protected output denied (%s): %s", plan.Denied, text)
			}
			row := map[string]any{"amount": 1, "n": 1, "флаг": 1}
			if strings.Contains(text, "КАК Contact") {
				row["contact"] = "79990009987"
			}
			if strings.HasPrefix(text, "ВЫБРАТЬ Label") {
				row["label"] = "HOUSE_987"
			}
			rows := []map[string]any{row}
			if err := plan.Apply(rows); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(text, "КАК Contact") && rows[0]["contact"] != nil {
				t.Fatalf("phone reached report output unmasked: %s", text)
			}
		}
	}
	if access.ReportOutputFilterAllowed(meta, "Phone") || access.ReportOutputFilterAllowed(meta, "LABEL") || access.ReportOutputFilterAllowed(meta, "Unknown") || !access.ReportOutputFilterAllowed(meta, "Amount") || !access.ReportOutputFilterAllowed(meta, "id") {
		t.Fatal("source-field filter gate")
	}
	// The report gate must never change the ordinary card/admin query policy.
	result, err := query.Compile("ВЫБРАТЬ Phone ИЗ Справочник.Protected", query.CompileOpts{Entities: []*metadata.Entity{meta}})
	if err != nil {
		t.Fatal(err)
	}
	rows := []map[string]any{{"phone": "79990009987"}}
	if err := access.QueryMaskPlanFor(&auth.User{IsAdmin: true}, result, lookup).Apply(rows); err != nil {
		t.Fatal(err)
	}
	if rows[0]["phone"] != "79990009987" {
		t.Fatal("ordinary admin policy changed")
	}
}

func TestReportOutputPolicyUnknownSourceFailsClosed(t *testing.T) {
	res := query.Result{Sources: []query.SourceRef{{Kind: "catalog", Name: "Missing"}}}
	if plan := access.ReportOutputQueryMaskPlan(&auth.User{IsAdmin: true}, res, nil); plan.Denied == "" {
		t.Fatal("unresolved source silently removed mandatory report protection")
	}
}

func TestOrdinaryMaskUnknownSourceFailsClosedWithoutChangingKnownSource(t *testing.T) {
	meta := &metadata.Entity{Name: "Known", Kind: metadata.KindCatalog, Fields: []metadata.Field{{Name: "Phone", Type: metadata.FieldTypeString, PII: true}}}
	compiled, err := query.Compile("ВЫБРАТЬ Phone ИЗ Справочник.Known", query.CompileOpts{Entities: []*metadata.Entity{meta}})
	if err != nil {
		t.Fatal(err)
	}
	reader := &auth.User{Roles: []*auth.Role{{Permissions: auth.Permission{Catalogs: map[string][]string{meta.Name: {"read"}}}}}}
	for _, user := range []*auth.User{nil, {IsAdmin: true}, reader} {
		if plan := access.QueryMaskPlanFor(user, compiled, nil); plan.Denied == "" {
			t.Fatal("unresolved ordinary source silently removed PII policy")
		}
		rows := []map[string]any{{"phone": "79990009987"}}
		plan := access.QueryMaskPlanFor(user, compiled, func(_, _ string) *metadata.Entity { return meta })
		if err := plan.Apply(rows); err != nil {
			t.Fatal(err)
		}
		if user == reader {
			if rows[0]["phone"] == "79990009987" {
				t.Fatal("known-source reader lost default mask")
			}
		} else if rows[0]["phone"] != "79990009987" {
			t.Fatal("ordinary known-source admin/nil privileges changed")
		}
	}
}

// Представление привязывается к источнику по алиасу: Наименование обычного
// справочника рядом с защищённым источником в подзапросе не отклоняется.
func TestReportOutputLabelBoundToSourceAlias(t *testing.T) {
	protected := &metadata.Entity{Name: "Branch", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Наименование", Type: metadata.FieldTypeString}, {Name: "Chat", Type: metadata.FieldTypeString, PII: true},
	}}
	plain := &metadata.Entity{Name: "Item", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Наименование", Type: metadata.FieldTypeString}, {Name: "Branch", Type: "reference:Branch", RefEntity: "Branch"},
	}}
	lookup := func(_, name string) *metadata.Entity {
		for _, e := range []*metadata.Entity{protected, plain} {
			if e.Name == name {
				return e
			}
		}
		return nil
	}
	compile := func(text string) query.Result {
		res, err := query.Compile(text, query.CompileOpts{Entities: []*metadata.Entity{protected, plain}})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	admin := &auth.User{IsAdmin: true}
	ok := "ВЫБРАТЬ Т.Имя КАК Имя ИЗ (ВЫБРАТЬ Н.Наименование КАК Имя ИЗ Справочник.Item КАК Н ЛЕВОЕ СОЕДИНЕНИЕ Справочник.Branch КАК Ф ПО Н.Branch = Ф.Ссылка) КАК Т"
	if plan := access.ReportOutputQueryMaskPlan(admin, compile(ok), lookup); plan.Denied != "" {
		t.Fatalf("plain label next to protected source denied: %s", plan.Denied)
	}
	for _, text := range []string{
		"ВЫБРАТЬ Т.Имя КАК Имя ИЗ (ВЫБРАТЬ Ф.Наименование КАК Имя ИЗ Справочник.Item КАК Н ЛЕВОЕ СОЕДИНЕНИЕ Справочник.Branch КАК Ф ПО Н.Branch = Ф.Ссылка) КАК Т",
		"ВЫБРАТЬ Т.Имя КАК Имя ИЗ (ВЫБРАТЬ Н.Branch.Наименование КАК Имя ИЗ Справочник.Item КАК Н) КАК Т",
		"ВЫБРАТЬ Т.Имя КАК Имя ИЗ (ВЫБРАТЬ Наименование КАК Имя ИЗ Справочник.Branch) КАК Т ЛЕВОЕ СОЕДИНЕНИЕ Справочник.Item КАК Н ПО Н.Branch = Т.Имя",
		// Одинаковый алиас X в двух подзапросах над разными таблицами.
		"ВЫБРАТЬ А.Имя КАК Имя, Б.Имя2 КАК Имя2 ИЗ (ВЫБРАТЬ X.Наименование КАК Имя ИЗ Справочник.Branch КАК X) КАК А ЛЕВОЕ СОЕДИНЕНИЕ (ВЫБРАТЬ X.Наименование КАК Имя2 ИЗ Справочник.Item КАК X) КАК Б ПО ИСТИНА",
		"ВЫБРАТЬ Б.Имя2 КАК Имя2, А.Имя КАК Имя ИЗ (ВЫБРАТЬ X.Наименование КАК Имя2 ИЗ Справочник.Item КАК X) КАК Б ЛЕВОЕ СОЕДИНЕНИЕ (ВЫБРАТЬ X.Наименование КАК Имя ИЗ Справочник.Branch КАК X) КАК А ПО ИСТИНА",
	} {
		if plan := access.ReportOutputQueryMaskPlan(admin, compile(text), lookup); plan.Denied == "" {
			t.Fatalf("protected label reached unmappable output: %s", text)
		}
	}
}
