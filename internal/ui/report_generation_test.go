package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/report/compose"
)

func TestComposedGroupRowNumber(t *testing.T) {
	spec := &report.Composition{Detail: true, Groupings: []string{"Direction"}, GroupRowNumber: true}
	res := &compose.Result{Groups: []*compose.Group{
		{Key: "A", Details: make([]compose.DetailRow, 2)},
		{Key: "B", Details: make([]compose.DetailRow, 1)},
	}}
	for _, numbered := range []bool{true, false, true} {
		spec.GroupRowNumber = numbered
		headers, rows := composedRows(res, spec)
		body := string(renderComposedTable(res, spec))
		if len(rows) != 5 || len(headers) != 1 || strings.Contains(headers[0], "№") != numbered {
			t.Fatalf("headers %v, rows %v", headers, rows)
		}
		if numbered {
			if rows[1][0] != 1 || rows[2][0] != 2 || rows[4][0] != 1 || strings.Count(body, ">1</td>") != 2 || strings.Count(body, ">2</td>") != 1 {
				t.Fatalf("%v %s", rows, body)
			}
		} else if strings.TrimSpace(rows[1][0].(string)) != "" || strings.Contains(body, ">1</td>") {
			t.Fatal(body)
		}
	}
}

func TestComposedGenerationHeading(t *testing.T) {
	at := time.Date(2026, 12, 18, 3, 4, 5, 0, time.UTC)
	spec := &report.Composition{}
	actor := &auth.User{Login: "login", FullName: "А Б"}
	if reportHeading(actor, spec, at) != "" {
		t.Fatal("unexpected default heading")
	}
	spec.GeneratedHeading = "Отчёт"
	if got := reportHeading(actor, spec, at); got != "Отчёт · Автор А Б · Дата формирования 18.12.2026 03:04:05" {
		t.Fatal(got)
	}
	actor.FullName = ""
	if !strings.Contains(reportHeading(actor, spec, at), "Автор login") || reportHeading(nil, spec, at) != "" {
		t.Fatal("actor")
	}
}
