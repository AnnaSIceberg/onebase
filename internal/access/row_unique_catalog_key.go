package access

import (
	"context"
	"fmt"
	"strings"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

func compileUniqueCatalogKey(ctx context.Context, p auth.RowPolicy, source *metadata.Entity, dc DecisionContext, lint bool) (storage.Predicate, error) {
	deny := storage.Predicate{Deny: true}
	if dc.Lookup == nil || p.ReferenceWhere != nil || p.ReferenceAncestors || p.TablePart != nil || p.LinkedDocument != nil ||
		p.LinkedInfoRegister != nil || p.Not != nil || len(p.All) != 0 || len(p.Any) != 0 || p.SameReference != "" ||
		p.TextReference != "" || p.Op != "" || p.SameAs != "" || p.Value.User != "" || p.Value.UserAttr != "" ||
		p.Value.UserCard != nil || p.Value.LiteralSet || p.Value.Literal != nil || p.Value.List != nil {
		return deny, fmt.Errorf("unique_catalog_key requires a single text field and a catalog key")
	}
	catalog := dc.Lookup.GetEntity(strings.TrimSpace(p.UniqueCatalogKey.Catalog))
	if catalog == nil || catalog.Kind != metadata.KindCatalog {
		return deny, fmt.Errorf("unique_catalog_key requires an existing catalog")
	}
	field, ok := concreteField(source, strings.TrimSpace(p.Field))
	key, keyOK := concreteField(catalog, strings.TrimSpace(p.UniqueCatalogKey.Field))
	if !ok || field.Type != metadata.FieldTypeString || field.RefEntity != "" || field.PII || field.ReportPII ||
		!keyOK || key.Type != metadata.FieldTypeString || key.RefEntity != "" || key.PII || key.ReportPII {
		return deny, fmt.Errorf("unique_catalog_key requires ordinary text keys")
	}
	lookup := &storage.UniqueCatalogKey{Catalog: catalog, Field: key}
	if !lint {
		reader, ok := dc.TableParts.(interface {
			HasUniqueCatalogKey(context.Context, *storage.UniqueCatalogKey, string) (bool, error)
		})
		if !ok {
			return deny, fmt.Errorf("unique_catalog_key storage is unavailable")
		}
		lookup.Match = func(value string) (bool, error) {
			return reader.HasUniqueCatalogKey(ctx, lookup, value)
		}
	}
	return storage.Predicate{Field: field.Name, UniqueCatalogKey: lookup}, nil
}
