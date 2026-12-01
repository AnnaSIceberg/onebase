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
		for _, field := range []string{"Phone", "House"} {
			if !decisions[field].Hidden() {
				t.Fatal("report field not hidden", field)
			}
		}
		// Представление из незащищённого поля (название филиала, номер
		// заявки) — не ПДн и в отчёте видно.
		if decisions["Label"].Masked() || access.ReportOutputLabelProtected(meta) {
			t.Fatal("ordinary label hidden in report")
		}
	}
	// Представление, собранное из поля под report_pii, скрыто.
	addressLabel := &metadata.Entity{Name: "AddressLabel", Kind: metadata.KindCatalog, Presentation: []string{"House"}, Fields: []metadata.Field{
		{Name: "House", Type: metadata.FieldTypeString, ReportPII: true}, {Name: "Label", Type: metadata.FieldTypeString},
	}}
	if !access.ReportOutputLabelProtected(addressLabel) {
		t.Fatal("label built from a report_pii field must stay protected")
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
		if rows[0]["contact"] != nil || rows[0]["title"] != "HOUSE_987 FLAT_654" || rows[0]["amount"] != 12345 {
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
	if access.ReportOutputFilterAllowed(meta, "Phone") || !access.ReportOutputFilterAllowed(meta, "LABEL") || access.ReportOutputFilterAllowed(meta, "Unknown") || !access.ReportOutputFilterAllowed(meta, "Amount") || !access.ReportOutputFilterAllowed(meta, "id") {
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

// Запасные строковые кандидаты LabelFields не делают представление
// защищённым: pii-поле филиала не скрывает его Наименование.
func TestReportOutputLabelProtectedUsesShownField(t *testing.T) {
	branch := &metadata.Entity{Name: "Branch", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Наименование", Type: metadata.FieldTypeString}, {Name: "Чат", Type: metadata.FieldTypeString, PII: true},
	}}
	if access.ReportOutputLabelProtected(branch) {
		t.Fatal("PII fallback candidate hid an ordinary branch name")
	}
	person := &metadata.Entity{Name: "Person", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Наименование", Type: metadata.FieldTypeString, PII: true}, {Name: "Код", Type: metadata.FieldTypeString},
	}}
	if !access.ReportOutputLabelProtected(person) {
		t.Fatal("personal name label must stay protected")
	}
}

func TestFixedReportInternalFields(t *testing.T) {
	feedback := &metadata.Entity{Name: "Feedback", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Phone", Type: metadata.FieldTypeString, PII: true},
		{Name: "Amount", Type: metadata.FieldTypeNumber},
	}}
	customer := &metadata.Entity{Name: "Customer", Kind: metadata.KindCatalog, Fields: feedback.Fields}
	meta := map[string]*metadata.Entity{feedback.Name: feedback, customer.Name: customer}
	lookup := func(_, name string) *metadata.Entity { return meta[name] }
	user := &auth.User{Roles: []*auth.Role{{Permissions: auth.Permission{Catalogs: map[string][]string{
		feedback.Name: {"read"}, customer.Name: {"read"},
	}}}}}
	for _, tc := range []struct {
		name, query string
		allowed     bool
	}{
		{
			name: "internal grouping",
			query: `ВЫБРАТЬ Т.N КАК N ИЗ
				(ВЫБРАТЬ КОЛИЧЕСТВО(*) КАК N ИЗ Справочник.Feedback КАК P СГРУППИРОВАТЬ ПО P.Phone) КАК Т`,
			allowed: true,
		},
		{
			name: "direct disclosure",
			query: `ВЫБРАТЬ Т.Hidden ИЗ
				(ВЫБРАТЬ P.Phone КАК Hidden ИЗ Справочник.Feedback КАК P) КАК Т`,
		},
		{
			name: "phone parameter through alias",
			query: `ВЫБРАТЬ Т.N ИЗ
				(ВЫБРАТЬ P.Phone КАК Hidden, P.Amount КАК N ИЗ Справочник.Feedback КАК P) КАК Т
				ГДЕ Т.Hidden = &PhoneParam`,
		},
		{
			name: "same field on other source",
			query: `ВЫБРАТЬ Т.N КАК N ИЗ
				(ВЫБРАТЬ КОЛИЧЕСТВО(*) КАК N ИЗ Справочник.Customer КАК P СГРУППИРОВАТЬ ПО P.Phone) КАК Т`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := query.Compile(tc.query, query.CompileOpts{Entities: []*metadata.Entity{feedback, customer}})
			if err != nil {
				t.Fatal(err)
			}
			plan := access.FixedReportOutputQueryMaskPlan(user, result, lookup, []string{"catalog:Feedback.Phone"})
			if (plan.Denied == "") != tc.allowed {
				t.Fatalf("fixed report allowed=%v, expected %v (denied %q)", plan.Denied == "", tc.allowed, plan.Denied)
			}
			if access.ReportOutputQueryMaskPlan(user, result, lookup).Denied == "" {
				t.Fatal("ordinary report masking admitted the query")
			}
		})
	}
}
