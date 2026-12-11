package launcher

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/ivantit66/onebase/internal/report"
	"gopkg.in/yaml.v3"
)

func TestConfiguratorReportVisibilityRoundTripHTTP(t *testing.T) {
	h, cfgDir := newFileBaseHandler(t)
	h.runner = NewRunner()
	path := writeCfgFile(t, cfgDir, "reports", "Periods.yaml", `name: Periods
params:
  - {name: ByHours, type: bool}
  - name: EndTime
    type: datetime
    default: "{{today | end_of_day}}"
    visible_when: {param: ByHours, equals: true}
  - {name: LegacyBranch, type: "reference:Branches", form_hidden: true}
  - {name: Branch, type: "reference:Branches", form_filter: true}
  - {name: Cutoff, type: datetime, default: "{{now}}", form_hidden: true, default_on_run: true}
query: ВЫБРАТЬ 1 КАК N
`)
	router := chi.NewRouter()
	router.Get("/bases/{id}/configurator", h.configuratorPage)
	router.Post("/bases/{id}/configurator/report", h.configuratorSaveReport)
	get := httptest.NewRecorder()
	router.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/bases/test/configurator?tab=tree", nil))
	if get.Code != 200 {
		t.Fatalf("GET: %d", get.Code)
	}
	form := browserSubmit(t, get.Body.String(), "/configurator/report")
	form.Set("title", "Period title")
	post := postCfg(t, "test", "/bases/test/configurator/report", form, h.configuratorSaveReport)
	if ok, message := cfgResponse(t, post); !ok {
		t.Fatal(message)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved report.Report
	if err := yaml.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Params) != 5 || saved.Params[1].VisibleWhen == nil || saved.Params[1].VisibleWhen.Equals == nil || !*saved.Params[1].VisibleWhen.Equals || saved.Params[1].Default != "{{today | end_of_day}}" {
		t.Fatalf("visibility/default lost: %+v", saved.Params)
	}
	if saved.Params[2].Name != "LegacyBranch" || !saved.Params[2].FormHidden {
		t.Fatalf("form_hidden lost: %+v", saved.Params[2])
	}
	if saved.Params[3].Name != "Branch" || !saved.Params[3].FormFilter {
		t.Fatalf("form_filter lost: %+v", saved.Params[3])
	}
	if cutoff := saved.Params[4]; cutoff.Name != "Cutoff" || !cutoff.DefaultOnRun || !cutoff.FormHidden || cutoff.Default != "{{now}}" {
		t.Fatalf("runtime default lost: %+v", cutoff)
	}
}
