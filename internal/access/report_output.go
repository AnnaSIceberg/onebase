package access

import (
	"context"
	"strings"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
)

type reportOutputContextKey struct{}

// WithReportOutput marks a server-selected report execution. No request header,
// browser context or global process flag can enable/disable this policy.
func WithReportOutput(ctx context.Context) context.Context {
	return context.WithValue(ctx, reportOutputContextKey{}, true)
}

func IsReportOutput(ctx context.Context) bool {
	v, _ := ctx.Value(reportOutputContextKey{}).(bool)
	return v
}

func ReportOutputFieldDecisions(u *auth.User, kind, name string, meta *metadata.Entity) map[string]FieldDecision {
	decisions := FieldDecisions(u, kind, name, meta)
	if decisions == nil {
		decisions = map[string]FieldDecision{}
	}
	for field, decision := range ReportOutputDecisions(meta) {
		decisions[field] = decision
	}
	return decisions
}

// ReportOutputDecisions is mandatory output policy, independent of roles and
// admin/disclosure privileges. Full addresses are hidden rather than parsed
// heuristically. Скрываются только поля pii/report_pii: представление
// (Наименование/Номер) сущности с ПДн — название филиала, номер заявки — само
// не ПДн и в отчёте нужно. Если представление собрано из ПДн, его поле
// помечается report_pii в конфигурации, и тогда оно скрыто как любое другое.
func ReportOutputDecisions(meta *metadata.Entity) map[string]FieldDecision {
	if meta == nil {
		return nil
	}
	out := map[string]FieldDecision{}
	for _, field := range meta.Fields {
		if field.PII || field.ReportPII {
			out[field.Name] = FieldDecision{Strategy: FieldHide}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ReportOutputLabelProtected — представление сущности в отчёте недоступно:
// под обязательной политикой ПДн поле, которым объект представляется. Это
// любое поле явного presentation или первое по правилу имён (metadata.
// LabelFields). Прочие строковые поля LabelFields — лишь запасные кандидаты:
// скрытое pii-поле маска удаляет из строки, и RowLabel его не возьмёт, поэтому
// ПДн-поле филиала не делает недоступным его Наименование.
func ReportOutputLabelProtected(meta *metadata.Entity) bool {
	decisions := ReportOutputDecisions(meta)
	if len(decisions) == 0 {
		return false
	}
	labels := metadata.LabelFields(meta)
	if len(meta.Presentation) == 0 && len(labels) > 1 {
		labels = labels[:1]
	}
	for _, field := range labels {
		if _, ok := decisions[field.Name]; ok {
			return true
		}
	}
	return false
}

// ReportOutputFilterAllowed checks an already proven SOURCE field. The caller
// must still prove output lineage/type and enforce ordinary object/row/field
// permissions. An alias, expression or saved client descriptor is not proof.
func ReportOutputFilterAllowed(meta *metadata.Entity, field string) bool {
	if meta == nil {
		return false
	}
	for name := range ReportOutputDecisions(meta) {
		if strings.EqualFold(name, field) {
			return false
		}
	}
	for _, f := range meta.Fields {
		if strings.EqualFold(f.Name, field) {
			return true
		}
	}
	return strings.EqualFold(field, "id") || strings.EqualFold(field, "Ссылка")
}

// ReportOutputQueryMaskPlan adds mandatory output restrictions to ordinary
// role masking. Use only at report boundaries; cards and ordinary queries keep
// their existing permissions. Filters/grouping on protected data fail closed.
func ReportOutputQueryMaskPlan(u *auth.User, res query.Result, lookup func(kind, name string) *metadata.Entity) QueryMaskPlan {
	return queryMaskPlanFor(u, res, lookup, true, requiredQueryFields{}, nil)
}

// FixedReportOutputQueryMaskPlan allows declared internal calculations in
// trusted report SQL. Output columns and request predicates still use the
// unmodified mandatory masking policy.
func FixedReportOutputQueryMaskPlan(u *auth.User, res query.Result, lookup func(kind, name string) *metadata.Entity, internalFields []string) QueryMaskPlan {
	return queryMaskPlanFor(u, res, lookup, true, requiredQueryFields{}, internalFields)
}
