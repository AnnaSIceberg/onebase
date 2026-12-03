package report

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

// UserCardDefault selects an alternate presentation default for references on
// the authenticated user's card. It does not change request values or access.
type UserCardDefault struct {
	UserCard       auth.UserCardSource `yaml:"user_card"`
	ReferenceField string              `yaml:"reference_field"`
	Equals         string              `yaml:"equals,omitempty"`
	EqualsAny      []string            `yaml:"equals_any,omitempty"`
	CopyReference  bool                `yaml:"copy_reference,omitempty"`
	Value          string              `yaml:"value"`
}

func (rule UserCardDefault) referenceIDs() ([]uuid.UUID, error) {
	values := rule.EqualsAny
	switch {
	case rule.Equals != "" && values == nil:
		values = []string{rule.Equals}
	case rule.Equals == "" && len(values) > 0:
	default:
		return nil, fmt.Errorf("user-card default requires exactly one of equals or equals_any")
	}
	refIDs := make([]uuid.UUID, 0, len(values))
	for _, value := range values {
		id, err := uuid.Parse(value)
		if err != nil || id == uuid.Nil {
			return nil, fmt.Errorf("user-card default requires reference UUIDs")
		}
		refIDs = append(refIDs, id)
	}
	return refIDs, nil
}

func userCardDefaultSource(p Param, lookup access.EntityLookup) (storage.UserCardDescriptor, *metadata.Entity, string, error) {
	rule := p.DefaultIfUserCard
	if rule == nil || p.Context != nil {
		return storage.UserCardDescriptor{}, nil, "", fmt.Errorf("user-card default requires an editable input")
	}
	if rule.CopyReference {
		if !strings.HasPrefix(p.Type, "reference:") || rule.Equals != "" || rule.EqualsAny != nil || rule.Value != "" {
			return storage.UserCardDescriptor{}, nil, "", fmt.Errorf("copy_reference requires a matching reference input without a comparison or value")
		}
	} else {
		if p.Type != "date" || strings.TrimSpace(rule.Value) == "" {
			return storage.UserCardDescriptor{}, nil, "", fmt.Errorf("user-card default requires a date input and a value")
		}
		if _, err := rule.referenceIDs(); err != nil {
			return storage.UserCardDescriptor{}, nil, "", err
		}
	}
	desc, err := access.ScalarUserCardDescriptor(&rule.UserCard, lookup)
	if err != nil {
		return desc, nil, "", err
	}
	if desc.Field.RefEntity != "" && !desc.Field.PII && !desc.Field.ReportPII {
		entity := lookup.GetEntity(desc.Field.RefEntity)
		if entity != nil && entity.Kind == metadata.KindCatalog {
			for _, f := range entity.Fields {
				if strings.EqualFold(f.Name, rule.ReferenceField) && f.RefEntity != "" && !f.PII && !f.ReportPII {
					if rule.CopyReference && !strings.EqualFold(p.Type, "reference:"+f.RefEntity) {
						return desc, nil, "", fmt.Errorf("copy_reference target does not match the parameter type")
					}
					return desc, entity, f.Name, nil
				}
			}
		}
	}
	return desc, nil, "", fmt.Errorf("user-card default requires a catalog reference field")
}

func predefinedDefaultCatalog(p Param, lookup access.EntityLookup) (string, error) {
	catalog, ref := strings.CutPrefix(p.Type, "reference:")
	if !ref || lookup == nil || p.Context != nil || p.Default != "" {
		return "", fmt.Errorf("default_predefined requires a catalog reference without another default or context")
	}
	entity := lookup.GetEntity(catalog)
	if entity != nil && entity.Kind == metadata.KindCatalog {
		for _, item := range entity.Predefined {
			if strings.EqualFold(item.Name, p.DefaultPredefined) {
				return entity.Name, nil
			}
		}
	}
	return "", fmt.Errorf("unknown predefined item %s.%s", catalog, p.DefaultPredefined)
}

// ResolveReportParamDefaults prepares stored references and user-card defaults
// before request values are applied.
func ResolveReportParamDefaults(ctx context.Context, rep *Report, variant string, db *storage.DB, lookup access.EntityLookup) []Param {
	params := rep.ParamsForVariant(variant)
	actor := auth.UserFromContext(ctx)
	if db == nil || rep.External {
		return params
	}
	selected := params
	cloned := false
	for i, p := range params {
		if p.DefaultPredefined != "" {
			catalog, err := predefinedDefaultCatalog(p, lookup)
			if err != nil {
				continue
			}
			id, err := db.GetPredefinedIDStr(ctx, catalog, p.DefaultPredefined)
			if err == nil {
				if !cloned {
					selected = slices.Clone(params)
					cloned = true
				}
				selected[i].Default = id
			}
			continue
		}
		if actor == nil || p.DefaultIfUserCard == nil {
			continue
		}
		desc, entity, field, err := userCardDefaultSource(p, lookup)
		if err != nil {
			continue
		}
		card, err := db.ReadUserCardSource(ctx, desc, actor.ID)
		if err != nil || !card.Available {
			continue
		}
		id, err := uuid.Parse(fmt.Sprint(card.Value))
		if err != nil || id == uuid.Nil {
			continue
		}
		record, err := db.GetByID(ctx, entity.Name, id, entity)
		if err != nil {
			continue
		}
		marked := fmt.Sprint(record["deletion_mark"])
		folder := fmt.Sprint(record["is_folder"])
		if marked == "true" || marked == "1" || folder == "true" || folder == "1" {
			continue
		}
		value, err := uuid.Parse(fmt.Sprint(record[field]))
		if err != nil || value == uuid.Nil {
			continue
		}
		resolved := p.DefaultIfUserCard.Value
		if p.DefaultIfUserCard.CopyReference {
			resolved = value.String()
		} else {
			want, _ := p.DefaultIfUserCard.referenceIDs()
			if !slices.Contains(want, value) {
				continue
			}
		}
		if !cloned {
			selected = slices.Clone(params)
			cloned = true
		}
		selected[i].Default = resolved
	}
	return selected
}
