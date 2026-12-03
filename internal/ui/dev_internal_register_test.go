package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/ivantit66/onebase/internal/dbtest"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestQueryConsoleKeepsInternalInfoRegistersPrivate(t *testing.T) {
	dbtest.ForEachDialect(t, func(t *testing.T, db *storage.DB) {
		ctx := context.Background()
		pub := stateInfoReg(false, false)
		priv := stateInfoReg(false, false)
		priv.Name = "СлужебноеСостояниеУзлов"
		priv.Internal = true
		registers := []*metadata.InfoRegister{pub, priv}
		if err := db.MigrateInfoRegisters(ctx, registers); err != nil {
			t.Fatal(err)
		}
		for _, data := range []struct {
			register *metadata.InfoRegister
			value    string
		}{{pub, "public-node-state"}, {priv, "private-node-state"}} {
			if err := db.InfoRegSet(ctx, data.register, map[string]any{"Узел": "Один"},
				map[string]any{"Состояние": data.value}, nil); err != nil {
				t.Fatal(err)
			}
		}
		reg := runtime.NewRegistry()
		reg.Load(runtime.LoadOptions{InfoRegs: registers})
		s := &Server{store: db, reg: reg}
		router := chi.NewRouter()
		s.Mount(router)
		physical := metadata.InfoRegTableName(priv.Name)
		for _, tc := range []struct {
			name, query string
			private     bool
		}{
			{"public", "ВЫБРАТЬ Состояние ИЗ РегистрСведений." + pub.Name, false},
			{"register", "ВЫБРАТЬ Состояние ИЗ РегистрСведений." + priv.Name, true},
			{"nested", "SELECT t.Состояние FROM (SELECT Состояние FROM InformationRegister." + priv.Name + ") AS t", true},
			{"physical", "SELECT состояние FROM " + physical, true},
			{"quoted physical", "SELECT состояние FROM '" + physical + "'", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				body, err := json.Marshal(map[string]string{"query": tc.query})
				if err != nil {
					t.Fatal(err)
				}
				req := httptest.NewRequest(http.MethodPost, "/ui/dev/query-exec", bytes.NewReader(body))
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
				}
				var response struct {
					Error string  `json:"error"`
					Rows  [][]any `json:"rows"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
					t.Fatal(err)
				}
				if tc.private {
					if !strings.HasPrefix(response.Error, "Ошибка запроса: служебный регистр") || len(response.Rows) != 0 {
						t.Fatalf("private source: %s", rec.Body.String())
					}
				} else if response.Error != "" || len(response.Rows) != 1 ||
					len(response.Rows[0]) != 1 || response.Rows[0][0] != "public-node-state" {
					t.Fatalf("public source: %s", rec.Body.String())
				}
			})
		}
		for _, source := range s.buildQuerySources("ru") {
			if strings.Contains(source.ID, priv.Name) {
				t.Fatalf("private register is listed as %q", source.ID)
			}
		}
		res, err := s.compileDSLQueryWithRowAccess(trustedDSLContext(ctx),
			"ВЫБРАТЬ Состояние ИЗ РегистрСведений."+priv.Name, nil)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := db.QueryAll(ctx, res.SQL)
		if err != nil || len(rows) != 1 || rows[0]["состояние"] != "private-node-state" {
			t.Fatalf("trusted source: %v, %v", rows, err)
		}
	})
}
