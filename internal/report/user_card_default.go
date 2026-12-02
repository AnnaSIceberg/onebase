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

// UserCardDefault selects an alternate presentation default for a reference on
// the authenticated user's card. It does not change request values or access.
type UserCardDefault struct {
	UserCard       auth.UserCardSource `yaml:"user_card"`
	ReferenceField string              `yaml:"reference_field"`
	Equals         string              `yaml:"equals"`
	Value          string              `yaml:"value"`
}

func userCardDefaultSource(p Param, lookup access.EntityLookup) (storage.UserCardDescriptor, *metadata.Entity, string, error) {
	rule := p.DefaultIfUserCard
	if rule == nil || p.Context != nil || p.Type != "date" || strings.TrimSpace(rule.Value) == "" {
		return storage.UserCardDescriptor{}, nil, "", fmt.Errorf("user-card default requires a date input and a value")
	}
	id, err := uuid.Parse(rule.Equals)
	if err != nil || id == uuid.Nil {
		return storage.UserCardDescriptor{}, nil, "", fmt.Errorf("user-card default requires a reference UUID")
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
					return desc, entity, f.Name, nil
				}
			}
		}
	}
	return desc, nil, "", fmt.Errorf("user-card default requires a catalog reference field")
}

// ResolveUserCardDefaults returns detached parameter metadata only when a
// configured default applies. A missing or ambiguous card keeps the base date.
func ResolveUserCardDefaults(ctx context.Context, rep *Report, variant string, db *storage.DB, lookup access.EntityLookup) []Param {
	params := rep.ParamsForVariant(variant)
	actor := auth.UserFromContext(ctx)
	if actor == nil || db == nil || rep.External {
		return params
	}
	selected := params
	cloned := false
	for i, p := range params {
		if p.DefaultIfUserCard == nil {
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
		want, _ := uuid.Parse(p.DefaultIfUserCard.Equals)
		if err != nil || value != want {
			continue
		}
		if !cloned {
			selected = slices.Clone(params)
			cloned = true
		}
		selected[i].Default = p.DefaultIfUserCard.Value
	}
	return selected
}
