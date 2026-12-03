package ui

import (
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
	"github.com/ivantit66/onebase/internal/testutil/browseracceptance"
)

// Разделы (подсистемы) — вкладками в тёмной верхней полосе, а не отдельной
// строкой под ней: рабочая область с разделами не ниже, чем без них.
// Два одинаковых сервера отличаются только наличием разделов.
func TestSubsystemTabsInTopbarBrowserAcceptance(t *testing.T) {
	browseracceptance.Require(t)
	serve := func(cfg Config, titles ...string) string {
		ctx := context.Background()
		db, err := storage.ConnectSQLite(ctx, filepath.Join(t.TempDir(), "shell.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		e := &metadata.Entity{Name: "Orders", Kind: metadata.KindDocument, Fields: []metadata.Field{{Name: "Номер", Type: metadata.FieldTypeString}}}
		if err := db.Migrate(ctx, []*metadata.Entity{e}); err != nil {
			t.Fatal(err)
		}
		if err := db.SaveFormOpenMode(ctx, storage.FormModeTabs); err != nil {
			t.Fatal(err)
		}
		repo := auth.NewRepo(db)
		if err := repo.EnsureSchema(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.Create(ctx, "admin", "secret123", "Иванов Алексей Сергеевич", true); err != nil {
			t.Fatal(err)
		}
		if cfg.CompactHeader {
			role := &auth.Role{
				Name: "ОператорКЦ",
				Permissions: auth.Permission{Documents: map[string][]string{
					"Orders": {"read"},
				}},
			}
			if err := repo.SyncRoles(ctx, []*auth.Role{role}); err != nil {
				t.Fatal(err)
			}
			for login, name := range map[string]string{"operator": "Петрова Анна Игоревна", "operator-fallback": "   "} {
				user, err := repo.Create(ctx, login, "secret123", name, false)
				if err != nil {
					t.Fatal(err)
				}
				if err := repo.AssignRole(ctx, user.ID, role.ID); err != nil {
					t.Fatal(err)
				}
			}
		}
		reg := runtime.NewRegistry()
		reg.Load(runtime.LoadOptions{Entities: []*metadata.Entity{e}})
		sections := make([]*metadata.Subsystem, 0, len(titles))
		for index, title := range titles {
			sections = append(sections, &metadata.Subsystem{
				Name: title, Title: title, Order: index + 1,
				Contents: metadata.SubsystemContents{Documents: []string{"Orders"}},
			})
		}
		reg.LoadSubsystems(sections)
		s := New(reg, db, interpreter.New(), repo, cfg, nil)
		router := chi.NewRouter()
		h := &auth.Handlers{Repo: repo}
		router.Post("/auth/login", h.LoginJSON)
		s.MountStatic(router)
		router.Group(func(r chi.Router) { r.Use(repo.Middleware); s.Mount(r) })
		server := httptest.NewServer(router)
		t.Cleanup(func() { s.CloseEventStreams(); server.Close(); s.Close() })
		return server.URL
	}
	withBar, plain := serve(Config{}, "Мессенджер", "Склад"), serve(Config{})
	compact := serve(Config{AppName: "oneservice-cc_v2", CompactHeader: true, UIExceptRoles: []string{"ОператорКЦ"}},
		"Справочники", "Мессенджер", "Документы", "Колл-центр", "Склад min", "Менеджер min",
		"Производство", "Склад", "ОТК", "Касса", "Управление телефонами", "Регистры",
		"МРМ", "Юрист", "ОГД", "Диагностика МРМ", "Реклама", "ОИП", "Обработки", "Администрирование")
	runCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "node", "node_modules/@playwright/test/cli.js", "test", "--config", "acceptance.config.js", "subsys-topbar.spec.js")
	cmd.Dir = filepath.Join(browseracceptance.Root(), "e2e")
	cmd.Env = append(os.Environ(), "OB_ACCEPTANCE_SUITE=subsys-topbar", "OB_ACCEPTANCE_URL="+withBar, "OB_ACCEPTANCE_PLAIN_URL="+plain, "OB_ACCEPTANCE_COMPACT_URL="+compact)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("subsystem topbar browser acceptance: %v", err)
	}
}
