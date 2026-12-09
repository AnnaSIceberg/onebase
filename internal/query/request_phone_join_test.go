package query_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestRequestPhoneJoinRequiresTrustedReportAndPhysicalAliases(t *testing.T) {
	fields := []metadata.Field{
		{Name: "Label", Type: metadata.FieldTypeString},
		{Name: "ТелефонМобильный", Type: metadata.FieldTypeString, PII: true},
		{Name: "ТелефонДомашний", Type: metadata.FieldTypeString, PII: true},
		{Name: "ТелефонРабочий", Type: metadata.FieldTypeString, PII: true},
	}
	ent := &metadata.Entity{Name: "А_Заявка", Kind: metadata.KindDocument, Fields: fields}
	other := &metadata.Entity{Name: "ДругойДокумент", Kind: metadata.KindDocument, Fields: fields}
	const (
		from = " ИЗ Документ.А_Заявка КАК З1 ВНУТРЕННЕЕ СОЕДИНЕНИЕ Документ.А_Заявка КАК З2 ПО "
		call = "ТЕЛЕФОНЫЗАЯВОКСОВПАДАЮТ(З1, З2)"
	)
	for _, dialect := range []storage.Dialect{storage.SQLiteDialect{}, storage.PgDialect{}} {
		t.Run(dialect.Name(), func(t *testing.T) {
			opts := query.CompileOpts{Dialect: dialect, Entities: []*metadata.Entity{ent, other}}
			valid := "ВЫБРАТЬ З1.Label" + from + call
			_, err := query.Compile(valid, opts)
			require.ErrorContains(t, err, "настроенном встроенном отчёте")

			opts.CompareRequestPhones = true
			res, err := query.Compile(valid, opts)
			require.NoError(t, err)
			require.Contains(t, res.SQL, "NOT IN ('', '(   )   -  -', '(495)   -  -')")
			require.NotContains(t, strings.ToLower(res.SQL), "телефонызаявоксовпадают")
			require.NotContains(t, strings.ToLower(strings.Join(res.ProjectionFields, " ")), "телефон")
			require.Len(t, res.Args, 0)

			for _, text := range []string{
				"ВЫБРАТЬ " + call + " КАК Совпадение" + from + "1 = 1",
				"ВЫБРАТЬ З1.Label" + from + "1 = 1 ГДЕ " + call,
				"ВЫБРАТЬ З1.Label" + strings.TrimSuffix(from, "ПО ") + call + " ПО 1 = 1",
				"ВЫБРАТЬ З1.Label" + from + "ТЕЛЕФОНЫЗАЯВОКСОВПАДАЮТ(З1, З1)",
				strings.Replace(valid, "Документ.А_Заявка КАК З2", "Документ.ДругойДокумент КАК З2", 1),
				strings.Replace(valid, "Документ.А_Заявка КАК З2", "(ВЫБРАТЬ * ИЗ Документ.А_Заявка) КАК З2", 1),
				"ВЫБРАТЬ Т.Label ИЗ (" + valid + ") КАК Т",
			} {
				_, err := query.Compile(text, opts)
				require.ErrorContains(t, err, "два псевдонима А_Заявка", text)
			}
		})
	}
}

func TestRequestCallPhoneJoinRequiresTrustedReportAndPhysicalAliases(t *testing.T) {
	bid := &metadata.Entity{Name: "А_Заявка", Kind: metadata.KindDocument, Fields: []metadata.Field{
		{Name: "ТелефонМобильный", Type: metadata.FieldTypeString, PII: true},
		{Name: "ТелефонДомашний", Type: metadata.FieldTypeString, PII: true},
		{Name: "ТелефонРабочий", Type: metadata.FieldTypeString, PII: true},
		{Name: "Дата", Type: metadata.FieldTypeDate},
	}}
	call := &metadata.Entity{Name: "А_Звонок", Kind: metadata.KindDocument, Fields: []metadata.Field{
		{Name: "Науфон_НомерЗвонящего", Type: metadata.FieldTypeString, PII: true},
		{Name: "Дата", Type: metadata.FieldTypeDate},
		{Name: "СозданМИКО", Type: metadata.FieldTypeBool},
	}}
	const from = " ИЗ Документ.А_Заявка КАК З ЛЕВОЕ СОЕДИНЕНИЕ Документ.А_Звонок КАК Осн ПО 1 = 1 ВНУТРЕННЕЕ СОЕДИНЕНИЕ Документ.А_Звонок КАК Зв ПО "
	const match = "ЗВОНОКПОТЕЛЕФОНУЗАЯВКИ(З, Осн, Зв)"
	for _, dialect := range []storage.Dialect{storage.SQLiteDialect{}, storage.PgDialect{}} {
		t.Run(dialect.Name(), func(t *testing.T) {
			opts := query.CompileOpts{Dialect: dialect, Entities: []*metadata.Entity{bid, call}}
			_, err := query.Compile("ВЫБРАТЬ Зв.Дата"+from+match, opts)
			require.ErrorContains(t, err, "только во встроенном отчёте")
			opts.CompareRequestPhones = true
			result, err := query.Compile("ВЫБРАТЬ Зв.Дата"+from+match, opts)
			require.NoError(t, err)
			require.Contains(t, result.SQL, "4950000001")
			require.NotContains(t, strings.ToLower(strings.Join(result.ProjectionFields, " ")), "номерзвонящего")
			_, err = query.Compile("ВЫБРАТЬ "+match+from+"1 = 1", opts)
			require.ErrorContains(t, err, "условии ПО")
		})
	}
}
