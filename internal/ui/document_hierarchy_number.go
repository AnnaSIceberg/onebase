package ui

import (
	"fmt"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
)

type hierarchyNumberLink struct {
	owner, target, field, branchField string
	hasExchangeNumber                 bool
}

type hierarchyNumberKey struct {
	target, branchField, branch, number string
}

func (g *documentHierarchy) indexNumberLink(entity *metadata.Entity) {
	form := pickManagedFormCtx(g.ctx, entity, "object")
	if form == nil || form.Actions["hierarchy"] == nil {
		return
	}
	decl := form.Actions["hierarchy"].NumberLink
	if decl == nil {
		return
	}
	target := g.entities[decl.Document]
	if target == nil || !g.hierarchyFieldReadable(entity, decl.Field) ||
		!g.hierarchyFieldReadable(entity, decl.BranchField) || !g.hierarchyFieldReadable(target, decl.BranchField) ||
		!g.hierarchyFieldReadable(target, "Номер") {
		return
	}
	g.numberLinks = append(g.numberLinks, hierarchyNumberLink{
		owner: entity.Name, target: target.Name, field: decl.Field, branchField: decl.BranchField,
		hasExchangeNumber: g.hierarchyFieldReadable(target, "НомерВ1С"),
	})
}

func (g *documentHierarchy) hierarchyFieldReadable(entity *metadata.Entity, name string) bool {
	decision, _ := fieldDecisionByName(g.s.fieldDecisions(g.ctx, entity), name)
	if decision.Masked() {
		return false
	}
	for _, field := range entity.Fields {
		if field.Name == name {
			return true
		}
	}
	return false
}

func (g *documentHierarchy) findNumberParent(link hierarchyNumberLink, branch, number string) (hierarchyRef, error) {
	if _, err := uuid.Parse(branch); err != nil || number == "" {
		return hierarchyRef{}, nil
	}
	key := hierarchyNumberKey{target: link.target, branchField: link.branchField, branch: branch, number: number}
	if cached, ok := g.numberCache[key]; ok {
		return cached, nil
	}
	numberCondition := "Д.Номер = &Номер"
	if link.hasExchangeNumber {
		numberCondition += " ИЛИ Д.НомерВ1С = &Номер"
	}
	text := fmt.Sprintf("ВЫБРАТЬ ПЕРВЫЕ 2 Д.Ссылка КАК Основание ИЗ Документ.%s КАК Д "+
		"ГДЕ Д.%s = &Филиал И (%s)", link.target, link.branchField, numberCondition)
	opts := g.opts
	// Resolve ambiguity before applying access. A hidden same-number document
	// must not cause a visible record to be linked by mistake. Only g.load
	// publishes a matched document, after its normal permissions and read hook.
	opts.RowFilters = nil
	opts.Params = map[string]any{"Филиал": branch, "Номер": number}
	res, err := query.Compile(text, opts)
	if err != nil {
		return hierarchyRef{}, err
	}
	rows, _, err := query.Run(g.ctx, g.s.store, &res)
	if err != nil {
		return hierarchyRef{}, err
	}
	var ref hierarchyRef
	if len(rows) == 1 {
		ref, _ = hierarchyRecordRef(rows[0], "Основание", link.target)
	}
	g.numberCache[key] = ref
	return ref, nil
}

func (g *documentHierarchy) findNumberChildren(found map[hierarchyRef]map[hierarchyRef]bool, frontier []*hierarchyNode, link hierarchyNumberLink) error {
	byBranch := make(map[string]map[string]hierarchyRef)
	for _, node := range frontier {
		if node.ref.entity != link.target {
			continue
		}
		branch := hierarchyString(node.row, link.branchField)
		numbers := []string{hierarchyString(node.row, "Номер")}
		if link.hasExchangeNumber {
			numbers = append(numbers, hierarchyString(node.row, "НомерВ1С"))
		}
		for _, number := range numbers {
			ref, err := g.findNumberParent(link, branch, number)
			if err != nil {
				return err
			}
			if ref != node.ref {
				continue
			}
			if byBranch[branch] == nil {
				byBranch[branch] = make(map[string]hierarchyRef)
			}
			byBranch[branch][number] = ref
		}
	}
	for branch, parents := range byBranch {
		numbers := make([]string, 0, len(parents))
		for number := range parents {
			numbers = append(numbers, number)
		}
		text := fmt.Sprintf("ВЫБРАТЬ Д.Ссылка КАК Потомок, Д.%s КАК НомерОснования "+
			"ИЗ Документ.%s КАК Д ГДЕ Д.%s = &Филиал И Д.%s В (&Номера)",
			link.field, link.owner, link.branchField, link.field)
		opts := g.opts
		opts.Params = map[string]any{"Филиал": branch, "Номера": numbers}
		res, err := query.Compile(text, opts)
		if err != nil {
			return err
		}
		rows, _, truncated, err := query.RunLimit(g.ctx, g.s.store, &res, documentHierarchyNodes)
		if err != nil {
			return err
		}
		g.truncated = g.truncated || truncated
		for _, row := range rows {
			parent := parents[hierarchyString(row, "НомерОснования")]
			child, ok := hierarchyRecordRef(row, "Потомок", link.owner)
			if parent.id != uuid.Nil && ok && !g.shown[child] {
				addHierarchyChild(found, parent, child)
			}
		}
	}
	return nil
}
