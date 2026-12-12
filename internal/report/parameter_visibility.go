package report

import (
	"fmt"
	"strings"
)

type ParamVisibility struct {
	Param  string `yaml:"param" json:"param"`
	Equals *bool  `yaml:"equals" json:"equals"`
}

// ParamBoolValue shares the report parser's semantics, including the explicit
// string "false" (which is truthy if passed directly to an HTML template).
func ParamBoolValue(value any) bool {
	if v, ok := value.(bool); ok {
		return v
	}
	if value == nil {
		return false
	}
	v, err := ParseParamValue(fmt.Sprint(value), Param{Type: "bool"}, ParamParseForm)
	result, _ := v.(bool)
	return err == nil && result
}

func ParamVisible(params []Param, param Param, values map[string]any) bool {
	if param.VisibleWhen == nil {
		return true
	}
	when := param.VisibleWhen
	if when.Equals == nil {
		return false
	}
	for _, source := range params {
		if source.Name == when.Param && source.Type == "bool" {
			return ParamBoolValue(values[source.Name]) == *when.Equals
		}
	}
	return false
}

func ValidateParamVisibility(rep *Report) error {
	byName := map[string][]Param{}
	for _, p := range rep.Params {
		if p.DefaultOnRun && (!p.FormHidden || strings.TrimSpace(p.Default) == "" || p.Context != nil) {
			return fmt.Errorf("parameter %s: default_on_run requires form_hidden and a default without a context binding", p.Name)
		}
		byName[p.Name] = append(byName[p.Name], p)
	}
	if rep.FormActions != nil {
		used := map[string]bool{}
		for _, pair := range rep.FormActions.ExclusiveFlags {
			for _, name := range pair {
				params := byName[name]
				if used[name] || len(params) != 1 || params[0].Type != "bool" || params[0].Context != nil || params[0].FormHidden {
					return fmt.Errorf("form_actions.exclusive_flags: %s must be a distinct visible bool parameter", name)
				}
				used[name] = true
			}
		}
		for _, name := range rep.FormActions.RememberParams {
			params := byName[name]
			if len(params) != 1 || params[0].Context != nil || params[0].FormHidden ||
				(params[0].Type != "bool" && params[0].Type != "date" && !strings.HasPrefix(params[0].Type, "reference:")) {
				return fmt.Errorf("form_actions.remember_params: %s must be a visible bool, date or reference parameter", name)
			}
		}
	}
	if rep.FormActions != nil && rep.FormActions.Write != nil {
		action := rep.FormActions.Write
		flags := byName[action.EnabledBy]
		if rep.External || strings.TrimSpace(rep.Query) == "" || rep.ResultProc == "" || action.Label == "" ||
			action.Register == "" || action.Procedure == "" || strings.EqualFold(action.Procedure, rep.ResultProc) ||
			len(flags) != 1 || flags[0].Type != "bool" || flags[0].Context != nil || flags[0].FormHidden {
			return fmt.Errorf("form_actions.write requires a project result procedure, a separate write procedure, a register and a visible boolean control")
		}
	}
	if period := rep.FormPeriod; period != nil {
		if period.Label == "" || period.Start == period.End {
			return fmt.Errorf("form_period requires a label and two distinct date parameters")
		}
		for _, name := range []string{period.Start, period.End} {
			params := byName[name]
			if len(params) != 1 || params[0].Type != "date" || params[0].Context != nil || params[0].FormHidden || params[0].FormFilter || params[0].VisibleWhen != nil {
				return fmt.Errorf("form_period: %s must be a visible date parameter", name)
			}
		}
	}
	for _, p := range rep.Params {
		when := p.VisibleWhen
		if when == nil {
			continue
		}
		sources := byName[when.Param]
		if len(sources) != 1 || sources[0].Type != "bool" || when.Equals == nil || p.Name == when.Param {
			return fmt.Errorf("parameter %s: visible_when requires another unique bool parameter and an explicit equals value", p.Name)
		}
	}
	return nil
}
