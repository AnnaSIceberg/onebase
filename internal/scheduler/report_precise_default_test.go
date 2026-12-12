package scheduler

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ivantit66/onebase/internal/report"
)

func TestRunOnlyDateTimeDefaultRoundTrip(t *testing.T) {
	moment := time.Date(2026, 12, 11, 18, 19, 1, 326720123, time.FixedZone("MSK", 3*60*60))
	param := report.Param{Name: "Cutoff", Type: "datetime", Default: "{{constant:Cutoff}}", DefaultOnRun: true}
	resolve := func(string) (any, error) { return moment, nil }
	raw, err := ResolveReportParamDefault(param, resolve)
	if err != nil || raw != "2026-12-11T18:19:01.326720123+03:00" {
		t.Fatalf("precise default = %q, err = %v", raw, err)
	}
	for _, mode := range []report.ParamParseMode{report.ParamParseForm, report.ParamParseAPI} {
		got, err := report.ParseParamValue(raw, param, mode)
		if current, ok := got.(time.Time); !ok || err != nil || !current.Equal(moment) {
			t.Fatalf("parsed default = %v, err = %v", got, err)
		}
	}
	param.DefaultOnRun = false
	if raw, err := ResolveReportParamDefault(param, resolve); err != nil || raw != "2026-12-11T18:19:01" {
		t.Fatalf("ordinary form default = %q, err = %v", raw, err)
	}
}

func TestRunOnlyDateTimeDefaultUsesReportCalendar(t *testing.T) {
	path := filepath.Join(t.TempDir(), "calendar.yaml")
	const data = "name: calendar\ncalendar_timezone: Europe/Moscow\nparams:\n" +
		"  - {name: Срез, type: datetime, default: '{{now}}', form_hidden: true, default_on_run: true}\n"
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	rep, err := report.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := ResolveReportParamDefault(rep.Params[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t.Fatal(err)
	}
	_, offset := parsed.Zone()
	if offset != 3*60*60 {
		t.Fatalf("precise default %q should use Moscow offset, got %d", raw, offset)
	}
}
