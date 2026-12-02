package storage

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
)

type ReferencePathStep struct {
	Owner   *metadata.Entity
	Field   metadata.Field
	RawUUID bool
}

// ReferenceEquality compares two reference paths, each optionally rooted in a raw GUID. Missing links and
// missing targets cannot grant access, even if both paths are empty.
type ReferenceEquality struct {
	Left, Right []ReferencePathStep
	Target      *metadata.Entity
}

func (e *ReferenceEquality) sql(qualifier string) string {
	if qualifier == "" && (e.Left[0].RawUUID || e.Right[0].RawUUID) {
		owner := e.Left[0].Owner
		switch owner.Kind {
		case metadata.KindCatalog, metadata.KindDocument:
			qualifier = metadata.TableName(owner.Name)
		case "inforeg":
			qualifier = metadata.InfoRegTableName(owner.Name)
		case "register":
			qualifier = metadata.RegisterTableName(owner.Name)
		}
	}
	left, right := referencePathSQL(e.Left, qualifier), referencePathSQL(e.Right, qualifier)
	targetKey := "id"
	if e.Left[len(e.Left)-1].RawUUID || e.Right[len(e.Right)-1].RawUUID {
		left, right = normalizedReferenceText(left), normalizedReferenceText(right)
		targetKey = "CAST(id AS TEXT)"
	}
	return "COALESCE((" + left + " = " + right + " AND " + left + " IN (SELECT " + targetKey + " FROM " +
		metadata.TableName(e.Target.Name) + ")), FALSE)"
}

func referencePathSQL(path []ReferencePathStep, qualifier string) string {
	expr := qualifyPredicateColumn(qualifier, metadata.ColumnName(path[0].Field))
	for i, step := range path[1:] {
		alias := fmt.Sprintf("ob_same_ref_%d", i)
		if strings.EqualFold(qualifier, alias) {
			alias += "_inner"
		}
		key := alias + ".id"
		if path[i].RawUUID {
			key = "CAST(" + key + " AS TEXT)"
			expr = normalizedReferenceText(expr)
		}
		expr = "(SELECT " + alias + "." + metadata.ColumnName(step.Field) + " FROM " +
			metadata.TableName(step.Owner.Name) + " " + alias + " WHERE " + key + " = " + expr + ")"
	}
	return expr
}

func normalizedReferenceText(value string) string {
	return "LOWER(TRIM(CAST(" + value + " AS TEXT)))"
}

func (e *ReferenceEquality) match(row map[string]any, resolver PredicateRefResolver) bool {
	if resolver == nil {
		return false
	}
	left, ok := referencePathValue(row, e.Left, resolver)
	if !ok {
		return false
	}
	right, ok := referencePathValue(row, e.Right, resolver)
	if !ok || left != right {
		return false
	}
	_, found := resolver(e.Target, left)
	return found
}

func referencePathValue(row map[string]any, path []ReferencePathStep, resolver PredicateRefResolver) (uuid.UUID, bool) {
	for i, step := range path {
		raw, _ := rowValue(row, step.Field.Name)
		id, ok := parseAnyUUID(raw)
		if step.RawUUID {
			text, isString := raw.(string)
			text = strings.Trim(text, " ")
			parsed, err := uuid.Parse(text)
			id, ok = parsed, isString && err == nil && strings.EqualFold(parsed.String(), text)
		}
		if !ok {
			return uuid.Nil, false
		}
		if i == len(path)-1 {
			return id, true
		}
		row, ok = resolver(path[i+1].Owner, id)
		if !ok {
			return uuid.Nil, false
		}
	}
	return uuid.Nil, false
}
