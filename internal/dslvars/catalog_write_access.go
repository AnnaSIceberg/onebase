package dslvars

import (
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

// writableCatalogRowsBuiltin checks existing visible rows in batches. The
// record writer still checks access to the persisted and proposed row on save.
func (c Common) writableCatalogRowsBuiltin(ctxSource interpreter.CtxSource) interpreter.BuiltinFunc {
	return func(args []any, _ string, _ int) (any, error) {
		empty := interpreter.NewArray(nil)
		if len(args) != 2 || c.Reg == nil || c.Store == nil {
			return empty, nil
		}
		catalog, nameOK := args[0].(string)
		requested, arrayOK := args[1].(*interpreter.Array)
		if !nameOK || !arrayOK || requested == nil {
			return empty, nil
		}
		ctx := ctxSource.Ctx()
		if ctx == nil {
			return empty, nil
		}
		actor := auth.UserFromContext(ctx)
		entity := c.Reg.GetEntity(strings.TrimSpace(catalog))
		if actor == nil || actor.ID == "" || entity == nil || entity.Kind != metadata.KindCatalog {
			return empty, nil
		}

		dc := access.RuntimeContext(c.Reg, c.Store)
		var filters []storage.Predicate
		for _, op := range []string{"read", "write"} {
			decision, err := access.DecideWithContext(ctx, actor, "catalog", entity.Name, op, entity, dc)
			if err != nil {
				return nil, err
			}
			if !decision.Allowed {
				return empty, nil
			}
			if decision.Predicate != nil {
				filters = append(filters, *decision.Predicate)
			}
		}
		params := storage.ListParams{RowFilterEvaluated: true, OutputFields: []metadata.Field{}}
		if len(filters) != 0 {
			params.RowFilter = &storage.Predicate{All: filters}
		}

		var allowed []any
		seen := map[uuid.UUID]bool{}
		for chunk := range slices.Chunk(requested.Iterate(), 256) {
			var ids []uuid.UUID
			for _, value := range chunk {
				raw, ok := value.(string)
				id, err := uuid.Parse(raw)
				if ok && err == nil && !seen[id] {
					ids = append(ids, id)
					seen[id] = true
				}
			}
			if len(ids) == 0 {
				continue
			}
			params.ChoiceSearchIDs = ids
			rows, err := c.Store.List(ctx, entity.Name, entity, params)
			if err != nil {
				return nil, err
			}
			for _, row := range rows {
				allowed = append(allowed, fmt.Sprint(row["id"]))
			}
		}
		return interpreter.NewArray(allowed), nil
	}
}
