package api

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	reportpkg "github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/storage"
)

// Validate before executing a report, including the composed JSON response.
// Report choices search history, including inactive/marked selected records.
// Folder exclusion, read permission, row access and dependent predicates apply.
func (h *handler) validateReportChoiceValues(ctx context.Context, rep *reportpkg.Report, values map[string]any) error {
	if err := reportpkg.ValidateReferenceChoices(rep.Params, values); err != nil {
		return err
	}
	visible := func(entity *metadata.Entity, value any, predicates []storage.ChoicePredicate, scoped bool) error {
		if value == nil || fmt.Sprint(value) == "" {
			return nil
		}
		id, err := uuid.Parse(fmt.Sprint(value))
		if err != nil || id == uuid.Nil || entity == nil {
			return fmt.Errorf("report choice is unavailable")
		}
		base := storage.ListParams{ExcludeFolders: true, ChoicePredicates: predicates}
		if canREST(ctx, string(entity.Kind), entity.Name, "read") {
			base, err = h.applyRowFilter(ctx, entity, "read", base)
			if err != nil {
				return err
			}
		} else {
			if !scoped {
				return fmt.Errorf("report choice is unavailable")
			}
			decision, err := access.QuerySourceReadDecision(ctx, auth.UserFromContext(ctx), string(entity.Kind), entity.Name,
				entity, access.RuntimeContext(h.reg, h.store))
			if err != nil {
				return err
			}
			if !decision.Allowed || decision.Unrestricted {
				return fmt.Errorf("report choice is unavailable")
			}
			base.RowFilter = decision.Predicate
			base.RowFilterEvaluated = true
		}
		allowed, err := h.store.ListContainsID(ctx, entity.Name, entity, id, base)
		if err != nil {
			return err
		}
		if !allowed {
			return fmt.Errorf("report parameter does not match its choice filter")
		}
		return nil
	}
	for _, p := range rep.Params {
		if len(p.ChoiceFilter) == 0 && p.FormReferenceChoice == "" {
			continue
		}
		target := h.reg.GetEntity(strings.TrimPrefix(p.Type, "reference:"))
		if target == nil {
			return fmt.Errorf("unknown report choice target")
		}
		var predicates []storage.ChoicePredicate
		for _, f := range p.ChoiceFilter {
			if f.ExcludeIfReferencedBy != "" {
				source, field, err := reportpkg.ResolveChoiceExclusion(f, target.Name, h.reg.GetEntity)
				if err != nil {
					return err
				}
				predicates = append(predicates, storage.ChoicePredicate{
					Exclusion: &storage.ChoiceExclusion{Catalog: source, Field: field},
				})
				continue
			}
			var source *metadata.Entity
			for _, field := range target.Fields {
				if strings.EqualFold(field.Name, f.Field) && field.RefEntity != "" {
					source = h.reg.GetEntity(field.RefEntity)
				}
			}
			if source == nil {
				return fmt.Errorf("invalid report choice source")
			}
			value := values[f.Param]
			if value == nil || fmt.Sprint(value) == "" {
				continue
			}
			if err := visible(source, value, nil, false); err != nil {
				return err
			}
			id, _ := uuid.Parse(fmt.Sprint(value))
			predicates = append(predicates, storage.ChoicePredicate{Field: f.Field, Op: metadata.FormChoiceOpEqual, Value: id})
		}
		scoped := rep.AllowsScopedDocumentChoice(auth.UserFromContext(ctx), h.reg, p, target)
		if err := visible(target, values[p.Name], predicates, scoped); err != nil {
			return err
		}
	}
	return nil
}
