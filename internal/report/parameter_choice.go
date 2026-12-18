package report

import (
	"fmt"
	"strings"

	"github.com/ivantit66/onebase/internal/metadata"
)

// ValidateParamChoices rejects ignored/mistyped metadata and dependency cycles.
func ValidateParamChoices(rep *Report, entities []*metadata.Entity) error {
	byEntity := map[string]*metadata.Entity{}
	for _, e := range entities {
		byEntity[strings.ToLower(e.Name)] = e
	}
	byParam := map[string]Param{}
	for _, p := range rep.Params {
		byParam[p.Name] = p
	}
	field := func(e *metadata.Entity, name string) *metadata.Field {
		for i := range e.Fields {
			if strings.EqualFold(e.Fields[i].Name, name) {
				return &e.Fields[i]
			}
		}
		return nil
	}
	groups := make(map[string]map[string]bool)
	for _, p := range rep.Params {
		if p.SaveInPreset {
			target, ref := strings.CutPrefix(p.Type, "reference:")
			e := byEntity[strings.ToLower(target)]
			if rep.External || !ref || e == nil || e.Kind != metadata.KindCatalog || p.FormHidden || p.Context != nil || p.FormReferenceChoice != "" {
				return fmt.Errorf("parameter %s: save_in_preset requires an editable configuration catalog reference", p.Name)
			}
		}
		if p.FormReferenceChoice != "" {
			target, isReference := strings.CutPrefix(p.Type, "reference:")
			e := byEntity[strings.ToLower(target)]
			if !isReference || e == nil || (e.Kind != metadata.KindCatalog && e.Kind != metadata.KindDocument) || p.FormHidden || p.FormFilter || p.VisibleWhen != nil || p.Context != nil || p.Default != "" || p.DefaultIfUserCard != nil {
				return fmt.Errorf("parameter %s: form_reference_choice requires an editable catalog or document reference without a default", p.Name)
			}
			group := groups[p.FormReferenceChoice]
			if group == nil {
				group = make(map[string]bool)
				groups[p.FormReferenceChoice] = group
			}
			if group[e.Name] {
				return fmt.Errorf("reference choice %s: duplicate entity %s", p.FormReferenceChoice, e.Name)
			}
			group[e.Name] = true
		}
		if p.ChoiceMultiple && (p.FormReferenceChoice != "" || p.SaveInPreset || p.Context != nil || p.DefaultIfUserCard != nil) {
			return fmt.Errorf("parameter %s: choice_multiple requires an independent catalog parameter", p.Name)
		}
		if len(p.ChoiceFilter) == 0 && p.ChoiceLabelSuffix == "" && !p.ChoiceMultiple && p.ChoiceOrderBy == "" && p.ChoiceQuery == "" && len(p.ChoiceQueryParams) == 0 {
			continue
		}
		if !strings.HasPrefix(p.Type, "reference:") {
			return fmt.Errorf("parameter %s: choice metadata requires reference type", p.Name)
		}
		e := byEntity[strings.ToLower(strings.TrimPrefix(p.Type, "reference:"))]
		if e == nil || e.Kind != metadata.KindCatalog {
			return fmt.Errorf("parameter %s: choice target must be a catalog", p.Name)
		}
		if p.ChoiceQuery != "" || len(p.ChoiceQueryParams) > 0 {
			if rep.External || p.Context != nil || p.FormReferenceChoice != "" || strings.TrimSpace(p.ChoiceQuery) == "" {
				return fmt.Errorf("parameter %s: choice_query requires a project catalog parameter", p.Name)
			}
			seenSources := map[string]bool{}
			for _, name := range p.ChoiceQueryParams {
				source, ok := byParam[name]
				if seenSources[name] || !ok || source.ChoiceMultiple || !strings.HasPrefix(source.Type, "reference:") || source.Context != nil {
					return fmt.Errorf("parameter %s: invalid choice_query source %s", p.Name, name)
				}
				seenSources[name] = true
			}
		}
		if p.ChoiceOrderBy != "" {
			f := field(e, p.ChoiceOrderBy)
			if f == nil || (f.Type != metadata.FieldTypeString && f.Type != metadata.FieldTypeNumber) {
				return fmt.Errorf("parameter %s: choice_order_by must name a string or number field", p.Name)
			}
		}
		for _, c := range p.ChoiceFilter {
			if c.ExcludeIfReferencedBy != "" {
				_, _, err := ResolveChoiceExclusion(c, e.Name, func(name string) *metadata.Entity {
					return byEntity[strings.ToLower(name)]
				})
				if err != nil {
					return fmt.Errorf("parameter %s: %w", p.Name, err)
				}
				continue
			}
			f := field(e, c.Field)
			src, ok := byParam[c.Param]
			if f == nil || f.RefEntity == "" || !ok || src.ChoiceMultiple || !strings.EqualFold(src.Type, "reference:"+f.RefEntity) {
				return fmt.Errorf("parameter %s: invalid choice field/parameter %s/%s", p.Name, c.Field, c.Param)
			}
		}
		seen := map[string]bool{}
		if len(p.ChoiceFilter) > 8 {
			return fmt.Errorf("parameter %s: maximum is 8 choice conditions", p.Name)
		}
		for _, c := range p.ChoiceFilter {
			key := strings.ToLower(c.Field)
			if c.ExcludeIfReferencedBy != "" {
				key = "exclude:" + strings.ToLower(c.ExcludeIfReferencedBy)
			}
			if seen[key] {
				return fmt.Errorf("parameter %s: duplicate choice field %s", p.Name, c.Field)
			}
			seen[key] = true
		}
		if p.ChoiceLabelSuffix != "" {
			f := field(e, p.ChoiceLabelSuffix)
			if f == nil || f.RefEntity == "" {
				return fmt.Errorf("parameter %s: choice_label_suffix must name a reference field", p.Name)
			}
		}
	}
	for label, group := range groups {
		if len(group) < 2 {
			return fmt.Errorf("reference choice %s requires at least two reference parameters", label)
		}
	}
	visiting, done := map[string]bool{}, map[string]bool{}
	var visit func(string) error
	visit = func(name string) error {
		if visiting[name] {
			return fmt.Errorf("report choice dependency cycle: %s", name)
		}
		if done[name] {
			return nil
		}
		visiting[name] = true
		for _, c := range byParam[name].ChoiceFilter {
			if c.ExcludeIfReferencedBy != "" {
				continue
			}
			if err := visit(c.Param); err != nil {
				return err
			}
		}
		visiting[name] = false
		done[name] = true
		return nil
	}
	for name := range byParam {
		if err := visit(name); err != nil {
			return err
		}
	}
	return nil
}

// ValidateReferenceChoices requires a single value across the alternative reference inputs.
func ValidateReferenceChoices(params []Param, values map[string]any) error {
	seen := make(map[string]bool)
	for _, p := range params {
		group := p.FormReferenceChoice
		value := values[p.Name]
		if group == "" || value == nil || fmt.Sprint(value) == "" {
			continue
		}
		if seen[group] {
			return fmt.Errorf("%s: выберите значение только одного типа", group)
		}
		seen[group] = true
	}
	return nil
}

func ResolveChoiceExclusion(filter ParamChoiceFilter, target string, lookup func(string) *metadata.Entity) (*metadata.Entity, metadata.Field, error) {
	name, field, ok := strings.Cut(filter.ExcludeIfReferencedBy, ".")
	if !ok || filter.Param != "" || filter.Field != "" {
		return nil, metadata.Field{}, fmt.Errorf("choice exclusion requires catalog.field as a separate condition")
	}
	source := lookup(name)
	if source != nil && source.Kind == metadata.KindCatalog {
		for _, candidate := range source.Fields {
			if strings.EqualFold(candidate.Name, field) && strings.EqualFold(candidate.RefEntity, target) {
				return source, candidate, nil
			}
		}
	}
	return nil, metadata.Field{}, fmt.Errorf("invalid catalog reference for choice exclusion")
}
