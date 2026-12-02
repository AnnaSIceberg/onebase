package storage

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/shopspring/decimal"
)

// UserCardDescriptor contains only statically resolved metadata. It grants a
// narrow infrastructure read, independent of RBAC/RLS of the catalog itself.
type UserCardDescriptor struct {
	Catalog              *metadata.Entity
	AccountField         metadata.Field
	Field                metadata.Field
	TablePart            *metadata.TablePart
	Through              *UserCardReference
	MatchCatalog         *UserCardCatalogMatch
	FallbackToReference  bool
	AllowEmpty           bool
	UniqueProjectedValue bool
	LatestInfoRegister   *metadata.InfoRegister
	// CompleteSet reads the distinct values of an explicitly configured reference assignment list.
	CompleteSet bool
}

// UserCardReference selects a field of the catalog referenced by a table-part column.
type UserCardReference struct {
	Catalog *metadata.Entity
	Column  metadata.Field
	Next    *UserCardReference
}

type UserCardCatalogMatch struct {
	Source *metadata.Entity
	Target *metadata.Entity
	Column metadata.Field
	Pairs  []UserCardFieldPair
}

type UserCardFieldPair struct {
	Source metadata.Field
	Target metadata.Field
}

func (d UserCardDescriptor) CatalogMatchKey() string {
	if d.MatchCatalog == nil {
		return ""
	}
	match := d.MatchCatalog
	key := match.Source.Name + "\x00" + match.Target.Name
	for _, pair := range match.Pairs {
		key += "\x00" + pair.Source.Name + "\x00" + pair.Target.Name
	}
	return key
}

func (d UserCardDescriptor) ColumnPath() string {
	if d.MatchCatalog != nil {
		return d.MatchCatalog.Column.Name
	}
	var parts []string
	for ref := d.Through; ref != nil; ref = ref.Next {
		parts = append(parts, ref.Column.Name)
	}
	return strings.Join(append(parts, d.Field.Name), ".")
}

type UserCardValue struct {
	Value     any
	Values    []any
	Available bool
}

// ReadUserCardSource reads uniqueness and values in ONE statement on the
// caller's connection/transaction. READ COMMITTED must not combine a card ID
// from one snapshot with table rows from another. Values outlive no decision.
func (db *DB) ReadUserCardSource(ctx context.Context, desc UserCardDescriptor, userID string) (UserCardValue, error) {
	id, err := uuid.Parse(userID)
	if err != nil {
		return UserCardValue{}, fmt.Errorf("user_card requires an authenticated UUID")
	}
	if desc.Catalog == nil || desc.Catalog.Kind != metadata.KindCatalog || !strings.EqualFold(desc.AccountField.RefEntity, "_users") {
		return UserCardValue{}, fmt.Errorf("invalid user_card descriptor")
	}
	d := db.dialect
	where := fmt.Sprintf("%s = %s", metadata.ColumnName(desc.AccountField), d.Placeholder(1))
	where += " AND " + deletionMarkWhere(d, true)
	if folder := folderScopeWhere(d, desc.Catalog, false, true); folder != "" {
		where += " AND " + folder
	}
	table := metadata.TableName(desc.Catalog.Name)
	tpTable := ""
	if desc.TablePart != nil {
		tpTable = metadata.TablePartTableName(desc.Catalog.Name, desc.TablePart.Name)
	}
	registerTable := ""
	if desc.LatestInfoRegister != nil {
		registerTable = metadata.InfoRegTableName(desc.LatestInfoRegister.Name)
	}
	cteName := func(name string) string {
		for strings.EqualFold(table, name) || strings.EqualFold(tpTable, name) || strings.EqualFold(registerTable, name) {
			name += "_"
		}
		return name
	}
	matched, countCTE, valuesCTE := cteName("__ob_user_card_matched"), cteName("__ob_user_card_count"), cteName("__ob_user_card_values")
	projection := "id, " + metadata.ColumnName(desc.Field) + " AS value"
	if desc.TablePart != nil || registerTable != "" {
		projection = "id"
	}
	sqlText := fmt.Sprintf(`WITH %s AS (
 SELECT %s FROM %s WHERE %s ORDER BY id LIMIT 2
 ), %s AS (SELECT COUNT(*) AS n FROM %s)`, matched, projection, table, where, countCTE, matched)
	args := []any{idArg(d, id)}
	if registerTable != "" {
		dimension := metadata.ColumnName(desc.LatestInfoRegister.Dimensions[0])
		period := linkedAssignmentTime(d, "r.period")
		now := linkedAssignmentTime(d, d.Placeholder(2))
		sqlText += fmt.Sprintf(` SELECT c.n, m.id, (
 SELECT r.%s FROM %s AS r WHERE r.%s = m.id AND %s <= %s
 ORDER BY %s DESC LIMIT 1
 ) FROM %s AS c LEFT JOIN %s AS m ON c.n = 1`,
			metadata.ColumnName(desc.Field), registerTable, dimension, period, now, period, countCTE, matched)
		args = append(args, time.Now())
	} else if desc.TablePart == nil {
		sqlText += fmt.Sprintf(` SELECT c.n, m.id, m.value
 FROM %s AS c LEFT JOIN %s AS m ON c.n = 1`, countCTE, matched)
	} else if desc.MatchCatalog != nil {
		match := desc.MatchCatalog
		if match.Source == nil || match.Target == nil || len(match.Pairs) < 2 {
			return UserCardValue{}, fmt.Errorf("invalid user_card catalog match")
		}
		pairs := make([]string, 0, len(match.Pairs))
		for _, pair := range match.Pairs {
			pairs = append(pairs, "s."+metadata.ColumnName(pair.Source)+" = f."+metadata.ColumnName(pair.Target))
		}
		sourceFolderScope := ""
		if match.Source.Hierarchical {
			sourceFolderScope = " AND s.is_folder = " + boolFalseLit(d)
		}
		// Form tuples on the same assigned direction. Distinct folder IDs
		// avoid counting the same match repeatedly when source rows repeat.
		limit := " LIMIT 1001"
		if desc.CompleteSet {
			limit = ""
		}
		sqlText += fmt.Sprintf(`
 SELECT c.n, f.id, f.id
 FROM %s AS c LEFT JOIN (
  SELECT DISTINCT f.id
  FROM %s AS v JOIN %s AS m ON v.parent_id = m.id
  JOIN %s AS s ON s.id = v.%s
  JOIN %s AS f ON %s
  WHERE f.is_folder = %s
    AND (f.deletion_mark IS NULL OR f.deletion_mark = %s)
    AND (s.deletion_mark IS NULL OR s.deletion_mark = %s)%s
  ORDER BY f.id%s
 ) AS f ON c.n = 1 ORDER BY f.id`, countCTE, tpTable, matched,
			metadata.TableName(match.Source.Name), metadata.ColumnName(match.Column),
			metadata.TableName(match.Target.Name), strings.Join(pairs, " AND "),
			boolTrueLit(d), boolFalseLit(d), boolFalseLit(d), sourceFolderScope, limit)
	} else {
		valueColumn := "v." + metadata.ColumnName(desc.Field)
		join, scope := "", ""
		previous := "v"
		var projectedTable string
		for index, ref := 0, desc.Through; ref != nil; index, ref = index+1, ref.Next {
			if ref.Catalog == nil || ref.Catalog.Kind != metadata.KindCatalog {
				return UserCardValue{}, fmt.Errorf("invalid user_card reference")
			}
			alias := fmt.Sprintf("projected_%d", index)
			projectedTable = metadata.TableName(ref.Catalog.Name)
			join += fmt.Sprintf(" JOIN %s AS %s ON %s.id = %s.%s",
				projectedTable, alias, alias, previous, metadata.ColumnName(ref.Column))
			if ref.Catalog.Hierarchical {
				scope += " AND " + alias + ".is_folder = " + boolFalseLit(d)
			}
			previous = alias
		}
		if desc.Through != nil {
			valueColumn = previous + "." + metadata.ColumnName(desc.Field)
			if desc.FallbackToReference {
				valueColumn = "COALESCE(" + valueColumn + ", " + previous + ".id)"
			}
			if desc.AllowEmpty && desc.Field.Type == metadata.FieldTypeString {
				// An optional string at the end of a reference path may be stored
				// as NULL or as an empty string. Neither supplies a value.
				scope += " AND " + valueColumn + " <> ''"
			}
			if desc.UniqueProjectedValue {
				scope += fmt.Sprintf(" AND NOT EXISTS (SELECT 1 FROM %s AS peer WHERE peer.%s = %s AND peer.id <> %s.id)",
					projectedTable, metadata.ColumnName(desc.Field), valueColumn, previous)
			}
		}
		if desc.Through != nil || desc.CompleteSet {
			scope += " AND " + valueColumn + " IS NOT NULL"
		}
		if desc.CompleteSet {
			if desc.Field.RefEntity != "" {
				// An unset reference is represented as NULL, an empty SQLite
				// string or the zero UUID. None supplies a member of the set.
				scope += " AND CAST(" + valueColumn + " AS TEXT) NOT IN ('','" + uuid.Nil.String() + "')"
			}
			sqlText += fmt.Sprintf(`, %s AS (
 SELECT DISTINCT %s AS value
 FROM %s AS v JOIN %s AS m ON v.parent_id = m.id%s
 CROSS JOIN %s AS c WHERE c.n = 1%s
 ) SELECT c.n, v.value, v.value
 FROM %s AS c LEFT JOIN %s AS v ON TRUE ORDER BY v.value`,
				valuesCTE, valueColumn, tpTable, matched, join, countCTE, scope, countCTE, valuesCTE)
		} else {
			// Limit RAW rows before deduplication. A NULL row ID after the left
			// join denotes an empty table part, not a selected empty value.
			sqlText += fmt.Sprintf(`, %s AS (
 SELECT v.id, v.строка AS row_number, %s AS value
 FROM %s AS v JOIN %s AS m ON v.parent_id = m.id%s
 CROSS JOIN %s AS c WHERE c.n = 1%s
 ORDER BY v.строка, v.id LIMIT 1001
 ) SELECT c.n, v.id, v.value
 FROM %s AS c LEFT JOIN %s AS v ON TRUE
 ORDER BY v.row_number, v.id`, valuesCTE, valueColumn, tpTable, matched, join, countCTE, scope, countCTE, valuesCTE)
		}
	}
	// Keep the ordinary read-only context gate: this statically read-only
	// statement starts with SELECT, with its CTEs inside the derived table.
	// No context flag is removed, and no write capability is introduced.
	sqlText = "SELECT * FROM (" + sqlText + ") AS __ob_user_card_source"
	rows, err := db.Query(ctx, sqlText, args...)
	if err != nil {
		return UserCardValue{}, fmt.Errorf("read user_card: %w", err)
	}
	defer rows.Close()
	var result UserCardValue
	seen := map[string]bool{}
	invalid, rawCount := false, 0
	for rows.Next() {
		var count int
		var rowID, raw any
		if err := rows.Scan(&count, &rowID, &raw); err != nil {
			return UserCardValue{}, err
		}
		if count != 1 {
			invalid = true
			continue
		}
		if rowID == nil {
			invalid = invalid || desc.TablePart == nil || (!desc.AllowEmpty && desc.MatchCatalog == nil)
			continue
		}
		rawCount++
		value, valid, err := db.userCardFieldValue(desc.Field, raw)
		if err != nil {
			return UserCardValue{}, err
		}
		if !valid {
			invalid = true
			continue
		}
		if desc.TablePart == nil {
			result.Value = value
		} else {
			key := fmt.Sprintf("%T:%v", value, value)
			if date, ok := value.(time.Time); ok {
				key = date.UTC().Format(time.RFC3339Nano)
			}
			if !seen[key] {
				seen[key] = true
				result.Values = append(result.Values, value)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return UserCardValue{}, err
	}
	if invalid || (!desc.CompleteSet && rawCount > 1000) {
		return UserCardValue{}, nil
	}
	result.Available = true
	return result, nil
}

func (db *DB) userCardFieldValue(field metadata.Field, raw any) (any, bool, error) {
	value := normalizeFieldValue(field, raw)
	if value == nil {
		return nil, false, nil
	}
	if s, ok := value.(string); ok && s == "" {
		return nil, false, nil
	}
	switch field.Type {
	case metadata.FieldTypeNumber:
		if _, ok := value.(decimal.Decimal); !ok {
			return nil, false, nil
		}
	case metadata.FieldTypeDate:
		if _, ok := value.(time.Time); !ok {
			return nil, false, nil
		}
	case metadata.FieldTypeBool:
		switch b := value.(type) {
		case bool:
		case int64:
			if b != 0 && b != 1 {
				return nil, false, nil
			}
			value = b == 1
		default:
			return nil, false, nil
		}
	case metadata.FieldTypeString:
		if _, ok := value.(string); !ok {
			return nil, false, nil
		}
	}
	if metadata.IsEnum(field.Type) {
		src := db.enumSourceOrNil()
		if src == nil {
			return nil, false, fmt.Errorf("user_card enumeration metadata is unavailable")
		}
		// Write validation accepts an unselected optional enum and trims its
		// identifier. An access source must contain a selected, exact identifier;
		// validate the same value that the policy will actually compare.
		selected, ok := value.(string)
		if !ok || selected == "<nil>" || selected != strings.TrimSpace(selected) {
			return nil, false, nil
		}
		en := src.GetEnum(metadata.EnumTypeName(field.Type))
		valid := false
		if en != nil {
			for _, id := range en.Values {
				if selected == id {
					valid = true
					break
				}
			}
		}
		if !valid {
			return nil, false, nil
		}
	}
	if field.RefEntity != "" {
		parsed, ok := parseAnyUUID(value)
		if !ok || parsed == uuid.Nil {
			return nil, false, nil
		}
		value = parsed
	}
	return value, true, nil
}
