package ui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/processor"
	"github.com/ivantit66/onebase/internal/realtime"
)

func TestProcessorProgrammaticCloseSurvivesRowActivationHTTP(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is required for the programmatic close HTTP test")
	}
	form := processorExecutionForm(
		&metadata.FormElement{Kind: metadata.FormElementButton, Name: "ПроверкаЗаказа",
			Handlers: map[metadata.FormEventType]string{metadata.FormEventOnClick: "ПроверитьЗаказ"}},
		&metadata.FormElement{Kind: metadata.FormElementTablePart, Name: "Результаты", DataPath: "Форма.Результаты",
			Children: []*metadata.FormElement{{Kind: metadata.FormElementColumn, Name: "Номер", DataPath: "Номер"}},
			Handlers: map[metadata.FormEventType]string{metadata.FormEventOnRowActivated: "СтрокаАктивизирована"}},
	)
	form.Attributes = []*metadata.FormAttribute{{Name: "Результаты", TypeRef: "ValueTable",
		Columns: []*metadata.FormAttributeColumn{{Name: "Номер", TypeRef: "string"}}}}
	proc := &processor.Processor{Name: "ПоискДляПроверкиЗакрытия", Forms: []*metadata.FormModule{form}}
	form.ProgramAST = mustParse(t, `
Процедура ПроверитьЗаказ()
	Данные = Новый Структура("вид,сущность", "processor", "ПоискДляПроверкиЗакрытия");
	ОтправитьУведомление("operator", "ui.закрытьФорму", Данные);
КонецПроцедуры

Процедура СтрокаАктивизирована()
	Сообщить("Строка активизирована");
КонецПроцедуры
`)
	srv, _ := newProcessorFormEventExecutionServer(t, proc, nil)
	srv.hub = realtime.NewHub()
	router := chi.NewRouter()
	user := &auth.User{ID: "test-operator", Login: "operator", IsAdmin: true}
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(auth.ContextWithUser(r.Context(), user)))
		})
	})
	srv.Mount(router)
	httpServer := httptest.NewServer(router)
	t.Cleanup(httpServer.Close)

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "--test", "--test-reporter=tap", "--test-name-pattern=programmatic close survives row activation through HTTP", "static/managed_close_intent_behavior_test.js")
	cmd.Env = append(os.Environ(), "ONEBASE_PROGRAMMATIC_CLOSE_HTTP_URL="+httpServer.URL)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("managed processor close: %v\n%s", err, output)
	}
}
