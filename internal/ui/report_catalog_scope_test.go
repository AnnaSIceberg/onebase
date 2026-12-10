package ui

import (
	"bytes"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

func TestFixedReportLinkedCatalogCaptionsHTTP(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		catalog := &metadata.Entity{Name: "FaultCaptions", Kind: metadata.KindCatalog, Fields: []metadata.Field{
			{Name: "Наименование", Type: metadata.FieldTypeString},
			{Name: "InScope", Type: metadata.FieldTypeBool},
			{Name: "AllowedByRole", Type: metadata.FieldTypeBool},
		}}
		link := metadata.Field{Type: "reference:FaultCaptions", RefEntity: catalog.Name}
		first, second := link, link
		first.Name, second.Name = "Fault1", "Fault2"
		claims := &metadata.Entity{Name: "FaultClaims", Kind: metadata.KindDocument, Fields: []metadata.Field{
			{Name: "Marker", Type: metadata.FieldTypeString},
			{Name: "InScope", Type: metadata.FieldTypeBool}, first, second,
		}}
		entities := []*metadata.Entity{catalog, claims}
		s := newSubmitTestServerOn(t, db, entities)
		s.ops = newOperationLimiter()
		t.Cleanup(s.Close)
		required := func(field string) auth.RowPolicies {
			return auth.RowPolicies{"read": {Field: field, Op: "eq", Value: auth.RowValue{Literal: true, LiteralSet: true}}}
		}
		enabled := true
		s.reg.SetMandatoryRowAccess(&auth.MandatoryRowAccess{Enabled: &enabled, Rules: auth.RowAccess{
			Catalogs:  map[string]auth.RowPolicies{catalog.Name: required("InScope")},
			Documents: map[string]auth.RowPolicies{claims.Name: required("InScope")},
		}})

		const query = `ВЫБРАТЬ Z.Marker КАК Marker, F1.Наименование КАК Caption1, F2.Наименование КАК Caption2
ИЗ Документ.FaultClaims КАК Z
ЛЕВОЕ СОЕДИНЕНИЕ Справочник.FaultCaptions КАК F1 ПО F1.Ссылка = Z.Fault1
ЛЕВОЕ СОЕДИНЕНИЕ Справочник.FaultCaptions КАК F2 ПО F2.Ссылка = Z.Fault2`
		reportWithLabels := &report.Report{Name: "FixedFaultReport", Query: query,
			FixedQueryCatalogScopeExceptions: map[string][]string{"Managers": {catalog.Name}},
			Variants:                         []report.ReportVariant{{Name: "Independent", Query: query}},
		}
		s.reg.Load(runtime.LoadOptions{Entities: entities, Reports: []*report.Report{
			reportWithLabels,
			{Name: "OrdinaryFaultReport", Query: query},
			{Name: "ExternalFaultReport", External: true, Query: query, FixedQueryCatalogScopeExceptions: reportWithLabels.FixedQueryCatalogScopeExceptions},
			{Name: "FaultCatalogReport", Query: "ВЫБРАТЬ F.Наименование КАК Caption ИЗ Справочник.FaultCaptions КАК F"},
		}})

		caption := func(name string, inScope, allowedByRole bool) string {
			id := uuid.New()
			require.NoError(t, db.Upsert(t.Context(), catalog.Name, id, map[string]any{
				"Наименование": name, "InScope": inScope, "AllowedByRole": allowedByRole,
			}, catalog))
			return id.String()
		}
		saveClaim := func(marker string, visible bool, fault1, fault2 string) {
			require.NoError(t, db.Upsert(t.Context(), claims.Name, uuid.New(), map[string]any{
				"Marker": marker, "InScope": visible, "Fault1": fault1, "Fault2": fault2,
			}, claims))
		}
		c1 := caption("FIRST_LINKED", false, true)
		c2 := caption("SECOND_LINKED", false, true)
		foreign := caption("FOREIGN_LABEL", false, true)
		roleDenied := caption("ROLE_DENIED_LABEL", false, false)
		caption("UNREFERENCED_LABEL", false, true)
		caption("ORDINARY_CATALOG_LABEL", true, true)
		saveClaim("OWN_CLAIM", true, c1, c2)
		saveClaim("CLAIM_WITH_ROLE_RESTRICTION", true, roleDenied, c2)
		saveClaim("FOREIGN_CLAIM", false, foreign, c1)

		permissions := auth.Permission{
			Reports:   map[string][]string{"FixedFaultReport": {"run"}, "OrdinaryFaultReport": {"run"}, "ExternalFaultReport": {"run"}, "FaultCatalogReport": {"run"}},
			Documents: map[string][]string{claims.Name: {"read"}},
			Catalogs:  map[string][]string{catalog.Name: {"read"}},
			RowAccess: auth.RowAccess{Catalogs: map[string]auth.RowPolicies{catalog.Name: required("AllowedByRole")}},
		}
		actor := func(role string, permissions auth.Permission) *auth.User {
			return &auth.User{ID: uuid.NewString(), Login: "report-reader", Roles: []*auth.Role{{Name: role, Permissions: permissions}}}
		}
		manager := actor("Managers", permissions)
		resultPath := "/ui/report/FixedFaultReport"
		read := func(path string) string {
			rec := tabularHTTP(s, manager, "fault-session", http.MethodPost, path, nil)
			require.Equal(t, http.StatusOK, rec.Code)
			return rec.Body.String()
		}
		assertScoped := func(output string) {
			require.True(t, strings.Contains(output, "OWN_CLAIM"), "visible claim missing")
			require.True(t, strings.Contains(output, "FIRST_LINKED"), "first caption missing")
			require.True(t, strings.Contains(output, "SECOND_LINKED"), "second caption missing")
			for _, absent := range []string{"FOREIGN_CLAIM", "FOREIGN_LABEL", "ROLE_DENIED_LABEL", "UNREFERENCED_LABEL", c1, c2} {
				require.False(t, strings.Contains(output, absent), "unexpected output marker %q", absent)
			}
		}
		assertScoped(read(resultPath))
		excel := tabularHTTP(s, manager, "fault-session", http.MethodGet, resultPath+"/excel", nil)
		require.Equal(t, http.StatusOK, excel.Code)
		workbook, err := excelize.OpenReader(bytes.NewReader(excel.Body.Bytes()))
		require.NoError(t, err)
		defer workbook.Close()
		rows, err := workbook.GetRows(workbook.GetSheetName(0))
		require.NoError(t, err)
		var cells []string
		for _, row := range rows {
			cells = append(cells, row...)
		}
		assertScoped(strings.Join(cells, "\n"))

		for _, path := range []string{"/ui/report/OrdinaryFaultReport", "/ui/report/ExternalFaultReport", resultPath + "?" + url.Values{"__variant": {"Independent"}}.Encode()} {
			body := read(path)
			require.Contains(t, body, "OWN_CLAIM")
			require.NotContains(t, body, "FIRST_LINKED")
			require.NotContains(t, body, "FOREIGN_CLAIM")
		}
		catalogPage := read("/ui/report/FaultCatalogReport")
		require.Contains(t, catalogPage, "ORDINARY_CATALOG_LABEL")
		require.NotContains(t, catalogPage, "FIRST_LINKED")
		other := tabularHTTP(s, actor("OtherRole", permissions), "other-session", http.MethodPost, resultPath, nil)
		require.Equal(t, http.StatusOK, other.Code)
		require.NotContains(t, other.Body.String(), "FIRST_LINKED")
		permissions.Catalogs = nil
		denied := tabularHTTP(s, actor("Managers", permissions), "denied-session", http.MethodPost, resultPath, nil)
		require.Equal(t, http.StatusForbidden, denied.Code)
	})
}
