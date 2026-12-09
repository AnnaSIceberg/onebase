package ui

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shopspring/decimal"
)

func TestTabularProgressReportsDistinctTextAtSamePercent(t *testing.T) {
	req := httptest.NewRequest("POST", "/ui/processor/Test/form-event", nil)
	req.Header.Set("Accept", tabularProgressType)
	response := httptest.NewRecorder()
	send := tabularProgressBuiltin(response, req, json.NewEncoder(response))
	for _, step := range []struct {
		index int64
		text  string
	}{
		{0, "Обрабатываем мастера: Первый"},
		{1, "Обрабатываем мастера: Второй"},
		{1, "Обрабатываем мастера: Второй"},
	} {
		if _, err := send([]any{decimal.NewFromInt(step.index), decimal.NewFromInt(200), step.text}, "", 0); err != nil {
			t.Fatal(err)
		}
	}
	frames := strings.Split(strings.TrimSpace(response.Body.String()), "\n")
	if len(frames) != 2 || !strings.Contains(frames[0], "Первый") || !strings.Contains(frames[1], "Второй") {
		t.Fatalf("progress frames = %q", frames)
	}
}
