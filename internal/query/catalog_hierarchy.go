package query

import (
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/i18n/i18nerr"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

// emitCatalogHierarchy expands the membership predicate without changing the
// outer source or its row-access predicate. The recursive part reads only IDs
// and parent links from the catalog already used by the query.
func (tr *translator) emitCatalogHierarchy() error {
	left := tr.pos - 1
	if left < 2 || !isReferenceName(lowerFast(tr.tokens[left].val)) ||
		tr.tokens[left-1].kind != tDot || tr.tokens[left-2].kind != tIdent ||
		(left >= 3 && tr.tokens[left-3].kind == tDot) {
		return i18nerr.Errorf("В ИЕРАРХИИ: укажите ссылку источника, например М.Ссылка")
	}
	scope, ok := tr.sourceCtx.scopeIDAt(left)
	if !ok {
		return i18nerr.Errorf("В ИЕРАРХИИ: не найден источник ссылки")
	}
	alias := lowerFast(tr.tokens[left-2].val)
	var catalog *metadata.Entity
	for _, source := range tr.columnSources[scope] {
		if source.qualifier != alias || source.tokenPos < 0 {
			continue
		}
		pos := source.tokenPos
		kind := upperFast(tr.tokens[pos].val)
		if kind != "СПРАВОЧНИК" && kind != "CATALOG" {
			break
		}
		name := lowerFast(tr.tokens[pos+2].val)
		for _, entity := range tr.opts.Entities {
			if lowerFast(entity.Name) == name && entity.Kind == metadata.KindCatalog && entity.Hierarchical {
				catalog = entity
				break
			}
		}
		break
	}
	if catalog == nil {
		return i18nerr.Errorf("В ИЕРАРХИИ: требуется иерархический справочник для %s", alias)
	}
	root := tr.peek(3)
	if tr.peek(2).kind != tLParen || tr.peek(4).kind != tRParen ||
		(root.kind != tStr && root.kind != tParam) {
		return i18nerr.Errorf("В ИЕРАРХИИ: ожидается одна ссылка группы в скобках")
	}
	placeholder := "NULL"
	var raw any = root.val
	if root.kind == tParam {
		raw = tr.paramValues[root.val]
	}
	if raw != nil && raw != "" {
		var id uuid.UUID
		switch value := raw.(type) {
		case uuid.UUID:
			id = value
		case string:
			id, _ = uuid.Parse(value)
		}
		if id == uuid.Nil {
			return i18nerr.Errorf("В ИЕРАРХИИ: ожидается UUID группы")
		}
		dialect := dialectOrDefault(tr.opts.Dialect)
		tr.args = append(tr.args, id.String())
		placeholder = dialect.Placeholder(len(tr.args)) + castSuffix(dialect, id.String())
	}
	tr.emit("IN")
	tr.emit(storage.CatalogSubtreeSQL(catalog.Name, placeholder))
	tr.pos += 5
	return nil
}
