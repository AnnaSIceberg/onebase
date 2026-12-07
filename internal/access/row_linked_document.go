package access

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

type linkedDocumentResolver interface {
	HasLinkedDocument(context.Context, *storage.LinkedDocument, uuid.UUID) (bool, error)
	HasLinkedDocumentText(context.Context, *storage.LinkedDocument, string) (bool, error)
}

type linkedCatalogReferenceResolver interface {
	HasLinkedCatalogReferences(context.Context, *storage.LinkedDocument, uuid.UUID, []uuid.UUID) (bool, error)
}

type compileRowLink func(auth.RowPolicy, *metadata.Entity) (storage.Predicate, error)

type linkedDocumentScopeKey struct{}

func rowLinkCompiler(ctx context.Context, user *auth.User, dc DecisionContext, root *metadata.Entity, op string, lint bool) compileRowLink {
	return func(p auth.RowPolicy, source *metadata.Entity) (storage.Predicate, error) {
		if p.UniqueCatalogKey != nil {
			return compileUniqueCatalogKey(ctx, p, source, dc, lint)
		}
		if p.LinkedInfoRegister != nil {
			// A referenced row is read while authorizing its dependent write.
			relationOp := op
			if op == "write" && !strings.EqualFold(source.Name, root.Name) {
				relationOp = "read"
			}
			return compileInfoRegisterLink(ctx, user, dc, relationOp, lint, p, source)
		}
		if p.TablePart != nil {
			// A reference policy reads the existing related object even when
			// authorizing a write to its dependent record. An information
			// register's owner_value also reads a separate catalog.
			relationOp := op
			if op == "write" && source != nil && root != nil &&
				(!strings.EqualFold(source.Name, root.Name) || root.Kind == "inforeg" && p.TablePart.OwnerValue != nil) {
				relationOp = "read"
			}
			return compileTablePartExists(ctx, p, source, user, dc, relationOp, lint)
		}
		deny := storage.Predicate{Deny: true}
		src, kind, rule := p.LinkedDocument, metadata.KindDocument, "linked_document"
		if p.LinkedCatalog != nil {
			if src != nil {
				return deny, fmt.Errorf("linked_document and linked_catalog are mutually exclusive")
			}
			src, kind, rule = p.LinkedCatalog, metadata.KindCatalog, "linked_catalog"
		}
		useRowID := source != nil && (source.Kind == metadata.KindCatalog || source.Kind == metadata.KindDocument) && strings.EqualFold(p.Field, "id")
		correlatedCatalog := kind == metadata.KindCatalog && src != nil && len(src.References) != 0
		if src != nil && (len(src.References) != 0 || src.RecordsOnly) && (kind != metadata.KindCatalog || src.TextKey) {
			return deny, fmt.Errorf("linked catalog options require a catalog with a reference key")
		}
		writeCorrelated := correlatedCatalog && source != nil && source.Kind == "inforeg" && (op == "write" || op == "delete")
		if (op != "read" && !writeCorrelated && !(op == "write" && useRowID && kind == metadata.KindDocument)) || dc.Lookup == nil || len(p.All) != 0 || len(p.Any) != 0 || p.Not != nil ||
			p.Op != "" || p.SameAs != "" || p.Value.User != "" || p.Value.UserAttr != "" ||
			p.Value.UserCard != nil || p.Value.LiteralSet || p.Value.Literal != nil || p.Value.List != nil {
			return deny, fmt.Errorf("%s requires a read reference or an immutable row id", rule)
		}
		if ctx.Value(linkedDocumentScopeKey{}) != nil {
			return deny, fmt.Errorf("nested %s is not supported", rule)
		}
		key := strings.TrimSpace(p.Field)
		ref, ok := referenceField(source, key)
		if src.TextKey {
			if source == nil || op != "read" {
				return deny, fmt.Errorf("linked_document text_key requires a string field on read")
			}
			ref, ok = concreteField(source, key)
			ok = ok && ref.Type == metadata.FieldTypeString && ref.RefEntity == ""
		} else if useRowID {
			ref, ok = metadata.Field{Name: "id", RefEntity: source.Name}, true
		}
		doc := dc.Lookup.GetEntity(strings.TrimSpace(src.Name))
		if !ok || doc == nil || doc.Kind != kind || len(src.Fields) == 0 {
			return deny, fmt.Errorf("%s requires a reference, a %s and its reference paths", rule, kind)
		}
		linked := &storage.LinkedDocument{
			Document: doc, RequireAll: op == "write" && !writeCorrelated || src.TextKey,
			TextKey: src.TextKey, RecordsOnly: src.RecordsOnly,
		}
		for _, reference := range src.References {
			comparison, err := linkedCatalogReference(reference, source, doc, dc.Lookup)
			if err != nil {
				return deny, err
			}
			linked.References = append(linked.References, comparison)
		}
		for _, path := range src.Fields {
			var tp *metadata.TablePart
			var field *metadata.Field
			if table, column, isPart := strings.Cut(strings.TrimSpace(path), "."); isPart {
				tp, field = storage.ChoiceTablePartColumn(doc, table, column)
			} else if f, found := concreteField(doc, table); found {
				field = &f
			}
			if src.TextKey && (field == nil || field.Type != metadata.FieldTypeString || field.RefEntity != "") {
				return deny, fmt.Errorf("linked_document text_key path %q must be a string field", path)
			}
			if field == nil || !strings.EqualFold(field.RefEntity, ref.RefEntity) {
				return deny, fmt.Errorf("%s path %q must reference %q", rule, path, ref.RefEntity)
			}
			linked.Links = append(linked.Links, storage.LinkedDocumentPath{TablePart: tp, Field: *field})
		}
		if !lint {
			if dc.LinkedDocuments == nil {
				return deny, fmt.Errorf("%s storage is unavailable", rule)
			}
			decision, err := DecideWithContext(context.WithValue(ctx, linkedDocumentScopeKey{}, true), user, string(doc.Kind), doc.Name, "read", doc, dc)
			if err != nil || !decision.Allowed {
				return deny, err
			}
			linked.Scope = decision.Predicate
			if correlatedCatalog {
				resolver, ok := dc.LinkedDocuments.(linkedCatalogReferenceResolver)
				if !ok {
					return deny, fmt.Errorf("linked catalog references are unavailable")
				}
				linked.MatchReferences = func(id uuid.UUID, references []uuid.UUID) (bool, error) {
					return resolver.HasLinkedCatalogReferences(ctx, linked, id, references)
				}
			} else if src.TextKey {
				linked.MatchText = func(key string) (bool, error) {
					return dc.LinkedDocuments.HasLinkedDocumentText(ctx, linked, key)
				}
			} else {
				linked.Match = func(id uuid.UUID) (bool, error) {
					return dc.LinkedDocuments.HasLinkedDocument(ctx, linked, id)
				}
			}
		}
		return storage.Predicate{Field: ref.Name, LinkedDocument: linked}, nil
	}
}

func linkedCatalogReference(rule auth.RowLinkedCatalogReference, source, catalog *metadata.Entity, lookup EntityLookup) (storage.LinkedCatalogReference, error) {
	var result storage.LinkedCatalogReference
	field, ok := referenceField(source, strings.TrimSpace(rule.Source))
	if !ok {
		return result, fmt.Errorf("linked catalog source %q must be a reference field", rule.Source)
	}
	target, entity, err := referenceEqualityPath(catalog, rule.Target, "", lookup)
	if err != nil {
		return result, err
	}
	if !strings.EqualFold(field.RefEntity, entity.Name) {
		return result, fmt.Errorf("linked catalog references must refer to the same entity")
	}
	result.Source, result.Target = field, target
	if rule.WhenEmpty != "" {
		result.WhenEmpty, _, err = referenceEqualityPath(catalog, rule.WhenEmpty, "", lookup)
		if err != nil {
			return storage.LinkedCatalogReference{}, err
		}
	}
	return result, nil
}
