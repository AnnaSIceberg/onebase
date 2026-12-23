package storage

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/shopspring/decimal"
)

// UserComparison is separate from route filters, form predicates and row access.
// The field name is resolved from metadata, never copied from the request into SQL.
type UserComparison struct {
	Field  string
	Op     string
	Values []string
}

func (c UserComparison) SQL(d Dialect, e *metadata.Entity, start int) (string, []any, error) {
	invalid := fmt.Errorf("invalid list comparison for %q", c.Field)
	var f *metadata.Field
	for i := range e.Fields {
		if e.Fields[i].Name == c.Field {
			f = &e.Fields[i]
			break
		}
	}
	if f == nil || f.ListHidden || len(c.Values) == 0 || len(c.Values) > 100 {
		return "", nil, invalid
	}
	col := metadata.ColumnName(*f)
	var args []any
	bind := func(v any) string { p := d.Placeholder(start + len(args)); args = append(args, v); return p }
	op, v := c.Op, c.Values[0]
	if f.RefEntity != "" {
		group := false
		switch op {
		case "group", "not_group":
			group = true
			fallthrough
		case "eq", "ne":
			if len(c.Values) != 1 {
				return "", nil, invalid
			}
		case "groups", "not_groups":
			group = true
		case "in", "not_in":
		default:
			return "", nil, invalid
		}
		var tests []string
		for _, x := range c.Values {
			id, err := uuid.Parse(x)
			if err != nil {
				return "", nil, invalid
			}
			p := bind(idArg(d, id))
			if group {
				tests = append(tests, col+" IN "+CatalogSubtreeSQL(f.RefEntity, p))
			} else {
				tests = append(tests, col+" = "+p)
			}
		}
		expr := "(" + strings.Join(tests, " OR ") + ")"
		if op == "ne" || strings.HasPrefix(op, "not_") {
			expr = "(" + col + " IS NULL OR NOT " + expr + ")"
		}
		return expr, args, nil
	}
	if f.Type == metadata.FieldTypeDate {
		ops := map[string][]string{"eq": {"="}, "ne": {"<>"}, "lt": {"<"}, "le": {"<="}, "gt": {">"}, "ge": {">="}, "oo": {">", "<"}, "cc": {">=", "<="}, "co": {">=", "<"}, "oc": {">", "<="}}[op]
		if len(ops) != len(c.Values) {
			return "", nil, invalid
		}
		var parts []string
		for i, cmp := range ops {
			raw := c.Values[i]
			var t time.Time
			var err error
			for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
				t, err = time.ParseInLocation(layout, raw, time.Local)
				if err == nil {
					break
				}
			}
			if err != nil || t.Year() < 1 {
				return "", nil, invalid
			}
			lhs := col
			bindTime := func(t time.Time) string {
				if d.Name() == "sqlite" {
					return "julianday(" + bind(t.Format(time.RFC3339Nano)) + ")"
				}
				return bind(t)
			}
			if d.Name() == "sqlite" {
				// Stored RFC3339 timestamps include their zone. Imported wall times
				// without an offset are local, like the calendar in the UI.
				lhs = "(CASE WHEN substr(" + col + ",-1)='Z' OR substr(" + col + ",-6,1) IN ('+','-') AND length(" + col + ")>=22 THEN julianday(" + col + ") ELSE julianday(" + col + ",'utc') END)"
			}
			if len(raw) == 10 {
				next := t.AddDate(0, 0, 1)
				switch cmp {
				case "=", "<>":
					expr := "(" + lhs + " >= " + bindTime(t) + " AND " + lhs + " < " + bindTime(next) + ")"
					if cmp == "<>" {
						expr = "NOT " + expr
					}
					parts = append(parts, expr)
					continue
				case ">":
					cmp = ">="
					t = next
				case "<=":
					cmp = "<"
					t = next
				}
			}
			parts = append(parts, lhs+" "+cmp+" "+bindTime(t))

		}
		expr := "(" + strings.Join(parts, " AND ") + ")"
		if op == "ne" {
			expr = "(" + col + " IS NULL OR " + expr + ")"
		}
		return expr, args, nil
	}
	if len(c.Values) != 1 {
		return "", nil, invalid
	}
	var expr string
	switch f.Type {
	case metadata.FieldTypeBool:
		if v != "true" && v != "false" {
			return "", nil, invalid
		}
		expr = "COALESCE(" + col + ",FALSE) = " + bind(v == "true")
	case metadata.FieldTypeString, metadata.FieldTypeRichText:
		lhs := d.LowerLike("COALESCE(" + col + ",'')")
		if op == "contains" || op == "not_contains" {
			escaped := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(v)
			expr = lhs + " LIKE " + d.LowerLike(bind("%"+escaped+"%")) + " ESCAPE '!'"
			if op == "not_contains" {
				expr = "NOT (" + expr + ")"
			}
			return expr, args, nil
		}
		expr = lhs + " = " + d.LowerLike(bind(v))
	case metadata.FieldTypeNumber:
		if len(v) > 96 || strings.ContainsAny(v, "eE") {
			return "", nil, invalid
		}
		n, err := decimal.NewFromString(strings.ReplaceAll(v, ",", "."))
		if err != nil {
			return "", nil, invalid
		}
		expr = "COALESCE(" + col + ",0) = CAST(" + bind(n.String()) + " AS NUMERIC)"
	default:
		return "", nil, invalid
	}
	switch op {
	case "eq":
	case "ne":
		expr = "NOT (" + expr + ")"
	default:
		return "", nil, invalid
	}
	return expr, args, nil
}
