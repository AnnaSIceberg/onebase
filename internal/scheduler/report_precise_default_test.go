package scheduler

import (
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

func TestReportDefaultsUseCalendarWithPreciseCutoff(t *testing.T) {
	rep, err := report.ParseBytes([]byte(`name: TestCalendar
calendar_timezone: America/New_York
params:
  - {name: Through, type: date, period_end_exclusive: true, default: "{{today}}"}
  - {name: Cutoff, type: datetime, form_hidden: true, default_on_run: true, default: "{{now}}"}
`))
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now().In(rep.CalendarLocation())
	day, err := ResolveReportParamDefault(rep.Params[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := ResolveReportParamDefault(rep.Params[1], nil)
	if err != nil {
		t.Fatal(err)
	}
	after := time.Now().In(rep.CalendarLocation())
	if day != before.Format(time.DateOnly) && day != after.Format(time.DateOnly) {
		t.Fatalf("date default = %q, calendar time between %v and %v", day, before, after)
	}
	cutoff, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil || cutoff.Before(before) || cutoff.After(after) ||
		raw != cutoff.In(rep.CalendarLocation()).Format(time.RFC3339Nano) {
		t.Fatalf("precise default = %q, err = %v, calendar time between %v and %v", raw, err, before, after)
	}
	got, err := report.ParseParamValue("2026-03-08", rep.Params[0], report.ParamParseForm)
	if end, ok := got.(time.Time); !ok || err != nil || end.Format(time.RFC3339) != "2026-03-09T00:00:00-04:00" {
		t.Fatalf("exclusive day end = %v, err = %v", got, err)
	}
}
