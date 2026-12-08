package ui

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/ivantit66/onebase/internal/incident"
)

func TestManagedFormCloseIntentRecordsEarlyPanic(t *testing.T) {
	s := &Server{incidents: incident.NewStore(8)}
	request := httptest.NewRequest(http.MethodPost, "/ui/document/А_Задача/form-close-intent", nil)
	response := httptest.NewRecorder()
	s.captureFormCloseResponse(response, request, &formCloseInvocation{}, func(http.ResponseWriter) {
		panic("synthetic failure before close envelope")
	})
	if response.Code != http.StatusInternalServerError ||
		!strings.Contains(response.Body.String(), "код инцидента") ||
		strings.Contains(response.Body.String(), "synthetic failure") {
		t.Fatalf("unexpected response: %d %s", response.Code, response.Body.String())
	}
	records := s.incidents.Recent("", 8)
	if len(records) != 1 || records[0].Kind != incident.KindPanic ||
		records[0].Text != "synthetic failure before close envelope" || records[0].Stack == "" {
		t.Fatalf("diagnostic missing: %+v", records)
	}
}

func TestManagedFormCloseIntentClientCancelKeepsReplayWithoutIncident(t *testing.T) {
	for _, tc := range []struct {
		name  string
		panic bool
		saved bool
	}{
		{name: "preload panic before write", panic: true},
		{name: "preload panic after write", panic: true, saved: true},
		{name: "ordinary error returned after cancellation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{incidents: incident.NewStore(8)}
			ledger := s.formCloseLedger()
			hash := sha256.Sum256([]byte("exact request body"))
			reservation, _, err := ledger.reserve(context.Background(), "operator", "key", hash)
			if err != nil {
				t.Fatal(err)
			}
			inv := &formCloseInvocation{
				intentID: "test-intent", reservation: reservation,
				saved: tc.saved,
			}
			if tc.saved {
				inv.savedID = "00000000-0000-4000-8000-000000000033"
				inv.version = 3
				inv.formURL = "/ui/document/А_Задача/" + inv.savedID
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			request := httptest.NewRequest(http.MethodPost, "/ui/document/А_Задача/form-close-intent", nil).WithContext(ctx)
			response := httptest.NewRecorder()
			s.captureFormCloseResponse(response, request, inv, func(w http.ResponseWriter) {
				cancel()
				if tc.panic {
					interpreter.RaiseUserError("Предзагрузка реквизитов Пользователи: get fields by ids Пользователи: " + ctx.Err().Error())
				}
				w.WriteHeader(http.StatusInternalServerError)
				respondJSON(json.NewEncoder(w), formEventResponse{Error: ctx.Err().Error()})
			})
			if response.Code != statusClientClosedRequest || response.Body.Len() != 0 {
				t.Errorf("cancelled request: status=%d body=%s", response.Code, response.Body)
			}
			if records := s.incidents.Recent("", 8); len(records) != 0 {
				t.Errorf("cancelled request recorded %d incident(s)", len(records))
			}
			_, replay, err := ledger.reserve(context.Background(), "operator", "key", hash)
			if err != nil || replay == nil {
				t.Fatalf("reservation did not complete: replay=%v err=%v", replay, err)
			}
			var result formEventResponse
			if err := json.Unmarshal(replay.body, &result); err != nil {
				t.Fatal(err)
			}
			if result.Close == nil || result.Close.IntentID != inv.intentID ||
				result.Close.Allowed || result.Close.Saved != tc.saved || result.Close.Reload != tc.saved {
				t.Fatalf("unsafe replay result: %+v", result.Close)
			}
			if tc.saved && (result.SavedID != inv.savedID || result.Version != inv.version || replay.status != http.StatusOK) {
				t.Fatalf("replay lost the committed write: %+v", result)
			}
			if !tc.saved && (result.SavedID != "" || replay.status != http.StatusConflict) {
				t.Fatalf("replay reported a successful unsaved close: %+v", result)
			}
		})
	}
}
