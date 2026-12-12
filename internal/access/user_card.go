package access

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

// UserCardResolver is an infrastructure reader, never a user-visible List.
type UserCardResolver interface {
	ReadUserCardSource(context.Context, storage.UserCardDescriptor, string) (storage.UserCardValue, error)
}

type rowSourceError struct{ cause error }

func (e rowSourceError) Error() string { return "row access source is temporarily unavailable" }
func (e rowSourceError) Unwrap() error { return e.cause }

type DecisionContext struct {
	Lookup              EntityLookup
	Resolver            UserCardResolver
	LinkedDocuments     linkedDocumentResolver
	TableParts          tablePartResolver
	LinkedInfoRegisters linkedInfoRegisterResolver
}

// RuntimeContext also supports storage ports without the optional reader;
// user_card then fails closed, while static policies continue to work.
func RuntimeContext(lookup EntityLookup, store any) DecisionContext {
	resolver, _ := store.(UserCardResolver)
	links, _ := store.(linkedDocumentResolver)
	tableParts, _ := store.(tablePartResolver)
	registerLinks, _ := store.(linkedInfoRegisterResolver)
	return DecisionContext{Lookup: lookup, Resolver: resolver, LinkedDocuments: links, TableParts: tableParts, LinkedInfoRegisters: registerLinks}
}

func userCardDescriptor(src *auth.UserCardSource, target *metadata.Entity, field string, lookup EntityLookup, op, textReference string) (storage.UserCardDescriptor, error) {
	desc, err := selectUserCardDescriptor(src, lookup)
	if err != nil {
		return storage.UserCardDescriptor{}, err
	}
	if desc.CompleteSet && op != "in" {
		return storage.UserCardDescriptor{}, fmt.Errorf("user_card: complete_set requires in")
	}
	if desc.AllowEmpty && op != "in" {
		return storage.UserCardDescriptor{}, fmt.Errorf("user_card: allow_empty requires in")
	}
	if desc.MatchCatalog != nil && op != "in" {
		return storage.UserCardDescriptor{}, fmt.Errorf("user_card: match_catalog requires in")
	}
	if desc.TablePart != nil {
		if op != "in" && op != "not_in" {
			return storage.UserCardDescriptor{}, fmt.Errorf("user_card: table-part sources require in or not_in")
		}
	} else if op != "eq" && op != "ne" && op != "" {
		return storage.UserCardDescriptor{}, fmt.Errorf("user_card: scalar sources require eq or ne")
	}
	fail := func(msg string) (storage.UserCardDescriptor, error) {
		return storage.UserCardDescriptor{}, fmt.Errorf("user_card: %s", msg)
	}
	// Dot navigation on the target is resolved independently of the source.
	for {
		head, rest, nested := strings.Cut(field, ".")
		if !nested {
			break
		}
		ref, ok := policyReferenceField(target, strings.TrimSpace(head), textReference)
		textReference = ""
		if !ok {
			return fail("unknown target reference")
		}
		target = lookup.GetEntity(ref.RefEntity)
		field = strings.TrimSpace(rest)
	}
	if target == nil {
		return fail("unknown target")
	}
	tf, ok := concreteField(target, field)
	if !ok && (strings.EqualFold(field, "id") || strings.EqualFold(field, "Ссылка")) &&
		strings.EqualFold(desc.Field.RefEntity, target.Name) {
		// Primary keys are references to their own entity for membership tests.
		return desc, nil
	}
	if !ok {
		return fail("target must be an ordinary field")
	}
	if !strings.EqualFold(string(tf.Type), string(desc.Field.Type)) || !strings.EqualFold(tf.RefEntity, desc.Field.RefEntity) {
		return fail("source and target field types must match")
	}
	return desc, nil
}

func selectUserCardDescriptor(src *auth.UserCardSource, lookup EntityLookup) (storage.UserCardDescriptor, error) {
	fail := func(msg string) (storage.UserCardDescriptor, error) {
		return storage.UserCardDescriptor{}, fmt.Errorf("user_card: %s", msg)
	}
	if lookup == nil {
		return fail("requires metadata lookup")
	}
	catalog := lookup.GetEntity(src.Catalog)
	if catalog == nil || catalog.Kind != metadata.KindCatalog {
		return fail("unknown catalog")
	}
	var account metadata.Field
	if src.Shorthand {
		count := 0
		for _, f := range catalog.Fields {
			if strings.EqualFold(f.RefEntity, "_users") {
				account = f
				count++
			}
		}
		if count != 1 {
			return fail("shorthand requires exactly one reference:_users field; use the full structure")
		}
	} else {
		f, ok := concreteField(catalog, src.AccountField)
		if !ok || !strings.EqualFold(f.RefEntity, "_users") {
			return fail("account_field must be reference:_users")
		}
		account = f
	}

	if src.LatestInfoRegister != nil {
		return latestUserCardDescriptor(src, catalog, account, lookup)
	}

	selector := *src
	column, referencedField, projected := strings.Cut(src.Column, ".")
	if projected {
		selector.Column = column
	}
	value, tablePart, err := userCardSelection(&selector, catalog)
	if err != nil {
		return fail(err.Error())
	}
	if src.AllowEmpty && tablePart == nil {
		return fail("allow_empty requires a table-part source")
	}
	if src.CompleteSet && (tablePart == nil || value.RefEntity == "") {
		return fail("complete_set requires a table-part reference column")
	}
	desc := storage.UserCardDescriptor{Catalog: catalog, AccountField: account, Field: value, TablePart: tablePart, AllowEmpty: src.AllowEmpty, CompleteSet: src.CompleteSet}
	var projectedCatalog *metadata.Entity
	if projected {
		next := &desc.Through
		for _, segment := range strings.Split(referencedField, ".") {
			projectedCatalog = lookup.GetEntity(desc.Field.RefEntity)
			if projectedCatalog == nil || projectedCatalog.Kind != metadata.KindCatalog || tablePart == nil {
				return fail("projected column requires a table-part catalog reference")
			}
			field, ok := concreteField(projectedCatalog, segment)
			if !ok {
				return fail("unknown projected field")
			}
			ref := &storage.UserCardReference{Catalog: projectedCatalog, Column: desc.Field}
			*next = ref
			next = &ref.Next
			desc.Field = field
		}
	}
	if src.UniqueProjectedValue {
		if !projected || !src.AllowEmpty || desc.Field.Type != metadata.FieldTypeString || src.MatchCatalog != nil {
			return fail("unique_projected_value requires a projected string and allow_empty, without match_catalog")
		}
		desc.UniqueProjectedValue = true
	}
	if src.MatchCatalog != nil {
		match, err := selectUserCardCatalogMatch(src.MatchCatalog, desc, lookup)
		if err != nil || src.FallbackToReference {
			return fail("match_catalog requires a direct catalog reference column and at least two compatible field pairs to a hierarchical catalog")
		}
		desc.MatchCatalog = match
		desc.Field = metadata.Field{Name: "id", Type: metadata.FieldType("reference:" + match.Target.Name), RefEntity: match.Target.Name}
	}
	if src.FallbackToReference {
		if projectedCatalog == nil || !strings.EqualFold(desc.Field.RefEntity, projectedCatalog.Name) {
			return fail("fallback_to_reference requires a projected reference to its own catalog")
		}
		desc.FallbackToReference = true
	}
	switch {
	case desc.Field.RefEntity != "", metadata.IsEnum(desc.Field.Type):
	case desc.Field.Type == metadata.FieldTypeString, desc.Field.Type == metadata.FieldTypeNumber,
		desc.Field.Type == metadata.FieldTypeBool, desc.Field.Type == metadata.FieldTypeDate:
	default:
		return fail("unsupported scalar type")
	}
	return desc, nil
}

func selectUserCardCatalogMatch(src *auth.UserCardCatalogMatch, desc storage.UserCardDescriptor, lookup EntityLookup) (*storage.UserCardCatalogMatch, error) {
	source := lookup.GetEntity(desc.Field.RefEntity)
	target := lookup.GetEntity(src.Catalog)
	if desc.TablePart == nil || desc.Through != nil || source == nil || source.Kind != metadata.KindCatalog ||
		target == nil || target.Kind != metadata.KindCatalog || !target.Hierarchical || len(src.Pairs) < 2 {
		return nil, fmt.Errorf("incompatible catalog match")
	}
	match := &storage.UserCardCatalogMatch{Source: source, Target: target, Column: desc.Field}
	sourceFields, targetFields := map[string]bool{}, map[string]bool{}
	for _, pair := range src.Pairs {
		from, fromOK := concreteField(source, pair.Source)
		to, toOK := concreteField(target, pair.Target)
		if !fromOK || !toOK || !strings.EqualFold(string(from.Type), string(to.Type)) ||
			!strings.EqualFold(from.RefEntity, to.RefEntity) || sourceFields[from.Name] || targetFields[to.Name] {
			return nil, fmt.Errorf("incompatible catalog match fields")
		}
		sourceFields[from.Name], targetFields[to.Name] = true, true
		match.Pairs = append(match.Pairs, storage.UserCardFieldPair{Source: from, Target: to})
	}
	return match, nil
}

func latestUserCardDescriptor(src *auth.UserCardSource, card *metadata.Entity, account metadata.Field, lookup EntityLookup) (storage.UserCardDescriptor, error) {
	fail := func(reason string) (storage.UserCardDescriptor, error) {
		return storage.UserCardDescriptor{}, fmt.Errorf("user_card latest_inforeg: %s", reason)
	}
	if src.Shorthand || src.Field != "" || src.Column != "" || src.TablePart != "" || src.FallbackToReference ||
		src.AllowEmpty || src.UniqueProjectedValue || src.MatchCatalog != nil || src.CompleteSet {
		return fail("requires its own selector")
	}
	registers, ok := lookup.(linkedInfoRegisterLookup)
	if !ok {
		return fail("requires information register metadata")
	}
	x := src.LatestInfoRegister
	register := registers.GetInfoRegister(x.Name)
	if register == nil || !register.Periodic || register.Recorder || len(register.Dimensions) != 1 {
		return fail("requires an independent periodic information register with one dimension")
	}
	dimension := register.Dimensions[0]
	if !strings.EqualFold(dimension.Name, x.Dimension) || !strings.EqualFold(dimension.RefEntity, card.Name) {
		return fail("dimension must reference the user card catalog")
	}
	for _, field := range register.Resources {
		if target := lookup.GetEntity(field.RefEntity); strings.EqualFold(field.Name, x.Field) && target != nil && target.Kind == metadata.KindCatalog && !field.PII && !field.ReportPII {
			return storage.UserCardDescriptor{Catalog: card, AccountField: account, Field: field, LatestInfoRegister: register}, nil
		}
	}
	return fail("field must be a non-PII resource referencing a catalog")
}

// Select only ordinary metadata fields. A partial or mixed selector must never
// fall back to the scalar source (including for programmatically built roles).
func userCardSelection(src *auth.UserCardSource, catalog *metadata.Entity) (metadata.Field, *metadata.TablePart, error) {
	if src.TablePart != "" || src.Column != "" {
		if src.Field != "" || src.TablePart == "" || src.Column == "" || src.Shorthand || strings.Contains(src.TablePart, ".") || strings.Contains(src.Column, ".") {
			return metadata.Field{}, nil, fmt.Errorf("choose field or the complete table_part/column selector")
		}
		for i := range catalog.TableParts {
			tp := &catalog.TableParts[i]
			if !strings.EqualFold(tp.Name, src.TablePart) {
				continue
			}
			for _, f := range tp.Fields {
				if strings.EqualFold(f.Name, src.Column) {
					return f, tp, nil
				}
			}
			return metadata.Field{}, nil, fmt.Errorf("unknown ordinary table-part column")
		}
		return metadata.Field{}, nil, fmt.Errorf("unknown source table part")
	}
	if src.Field == "" || strings.Contains(src.Field, ".") {
		return metadata.Field{}, nil, fmt.Errorf("ordinary scalar field is required")
	}
	f, ok := concreteField(catalog, src.Field)
	if !ok {
		return metadata.Field{}, nil, fmt.Errorf("unknown ordinary source field")
	}
	return f, nil, nil
}

// prepareCardPolicy walks every branch before boolean evaluation. Unavailable
// reaches the root of this role, including through NOT and permissive ANY.
func prepareCardPolicy(ctx context.Context, p auth.RowPolicy, u *auth.User, meta *metadata.Entity, dc DecisionContext, validate bool) (auth.RowPolicy, bool, error) {
	if p.LinkedInfoRegister != nil && p.LinkedInfoRegister.WhenMissing != nil {
		local := *p.LinkedInfoRegister
		fallback, unavailable, err := prepareCardPolicy(ctx, *local.WhenMissing, u, meta, dc, validate)
		local.WhenMissing = &fallback
		p.LinkedInfoRegister = &local
		return p, unavailable, err
	}
	if p.ReferenceWhere != nil {
		reference, err := referenceWhereTarget(p, meta, dc.Lookup)
		if err != nil {
			return p, false, err
		}
		where, unavailable, err := prepareCardPolicy(ctx, *p.ReferenceWhere, u, reference.RefEntity, dc, validate)
		p.ReferenceWhere = &where
		return p, unavailable, err
	}
	if p.TablePart != nil {
		_, part, register, _, err := tablePartPolicyTarget(p, meta, dc.Lookup)
		if err != nil {
			return p, false, err
		}
		where, unavailable, err := prepareCardPolicy(ctx, *p.TablePart.Where, u, tablePartRow(part, register), dc, validate)
		local := *p.TablePart
		local.Where = &where
		p.TablePart = &local
		return p, unavailable, err
	}
	unavailable := false
	walk := func(in auth.RowPolicy) (auth.RowPolicy, error) {
		out, missing, err := prepareCardPolicy(ctx, in, u, meta, dc, validate)
		unavailable = unavailable || missing
		return out, err
	}
	if len(p.All) > 0 {
		p.All = append([]auth.RowPolicy(nil), p.All...)
		for i := range p.All {
			var err error
			p.All[i], err = walk(p.All[i])
			if err != nil {
				return p, false, err
			}
		}
	} else if len(p.Any) > 0 {
		p.Any = append([]auth.RowPolicy(nil), p.Any...)
		for i := range p.Any {
			var err error
			p.Any[i], err = walk(p.Any[i])
			if err != nil {
				return p, false, err
			}
		}
	} else if p.Not != nil {
		n, err := walk(*p.Not)
		if err != nil {
			return p, false, err
		}
		p.Not = &n
	} else if p.Value.UserCard != nil {
		if p.Value.User != "" || p.Value.UserAttr != "" || p.Value.List != nil || p.Value.LiteralSet || p.Value.Literal != nil {
			return p, false, fmt.Errorf("user_card conflicts with another value source")
		}
		desc, err := userCardDescriptor(p.Value.UserCard, meta, p.Field, dc.Lookup, p.Op, p.TextReference)
		if err != nil {
			return p, false, err
		}
		var result storage.UserCardValue
		if validate {
			result = storage.UserCardValue{Available: true, Value: "_lint_card_value"}
			switch desc.Field.Type {
			case metadata.FieldTypeNumber:
				result.Value = 0
			case metadata.FieldTypeBool:
				result.Value = false
			case metadata.FieldTypeDate:
				result.Value = time.Unix(0, 0)
			}
			if desc.Field.RefEntity != "" {
				result.Value = uuid.MustParse("00000000-0000-0000-0000-000000000001")
			}
		} else {
			if dc.Resolver == nil {
				return p, false, fmt.Errorf("user_card requires a runtime resolver")
			}
			result, err = readUserCardSource(ctx, dc.Resolver, desc, u.ID)
			if err != nil {
				slog.Error("row access source read failed", "error", err)
				return p, false, rowSourceError{cause: err}
			}
		}
		unavailable = !result.Available
		if desc.TablePart != nil {
			if validate {
				result.Values = []any{result.Value}
			}
			p.Value = auth.RowValue{List: result.Values}
			if (desc.MatchCatalog != nil || desc.AllowEmpty) && result.Available && len(result.Values) == 0 {
				p.Value = auth.RowValue{Literal: []any{}, LiteralSet: true}
			}
		} else {
			p.Value = auth.RowValue{Literal: result.Value, LiteralSet: true}
		}
	}
	return p, unavailable, nil
}

// CanonicalRowAccess returns a detached copy with full, canonically spelled
// source descriptors for documentation/editors. It never reads card data.
func CanonicalRowAccess(in auth.RowAccess, lookup EntityLookup) (auth.RowAccess, error) {
	var canonical func(auth.RowPolicy) (auth.RowPolicy, error)
	canonical = func(p auth.RowPolicy) (auth.RowPolicy, error) {
		if p.LinkedInfoRegister != nil && p.LinkedInfoRegister.WhenMissing != nil {
			local := *p.LinkedInfoRegister
			fallback, err := canonical(*local.WhenMissing)
			if err != nil {
				return p, err
			}
			local.WhenMissing = &fallback
			p.LinkedInfoRegister = &local
		}
		if p.ReferenceWhere != nil {
			where, err := canonical(*p.ReferenceWhere)
			if err != nil {
				return p, err
			}
			p.ReferenceWhere = &where
		}
		if p.TablePart != nil && p.TablePart.Where != nil {
			local := *p.TablePart
			where, err := canonical(*local.Where)
			if err != nil {
				return p, err
			}
			local.Where = &where
			p.TablePart = &local
		}
		if p.Value.UserCard != nil {
			src := p.Value.UserCard
			if lookup == nil {
				return p, fmt.Errorf("user_card requires metadata lookup")
			}
			desc, err := selectUserCardDescriptor(src, lookup)
			if err != nil {
				return p, err
			}
			p.Value.UserCard = &auth.UserCardSource{Catalog: desc.Catalog.Name, AccountField: desc.AccountField.Name, Field: desc.Field.Name}
			if desc.LatestInfoRegister != nil {
				p.Value.UserCard.Field = ""
				p.Value.UserCard.LatestInfoRegister = &auth.UserCardLatestInfoRegister{
					Name: desc.LatestInfoRegister.Name, Dimension: desc.LatestInfoRegister.Dimensions[0].Name, Field: desc.Field.Name,
				}
			}
			if desc.TablePart != nil {
				p.Value.UserCard.Field = ""
				p.Value.UserCard.TablePart = desc.TablePart.Name
				p.Value.UserCard.Column = desc.ColumnPath()
				p.Value.UserCard.FallbackToReference = desc.FallbackToReference
				p.Value.UserCard.AllowEmpty = desc.AllowEmpty
				p.Value.UserCard.CompleteSet = desc.CompleteSet
				p.Value.UserCard.UniqueProjectedValue = desc.UniqueProjectedValue
				if match := desc.MatchCatalog; match != nil {
					spec := &auth.UserCardCatalogMatch{Catalog: match.Target.Name}
					for _, pair := range match.Pairs {
						spec.Pairs = append(spec.Pairs, auth.UserCardFieldPair{Source: pair.Source.Name, Target: pair.Target.Name})
					}
					p.Value.UserCard.MatchCatalog = spec
				}
			}
		}
		p.All = append([]auth.RowPolicy(nil), p.All...)
		p.Any = append([]auth.RowPolicy(nil), p.Any...)
		for i := range p.All {
			var err error
			p.All[i], err = canonical(p.All[i])
			if err != nil {
				return p, err
			}
		}
		for i := range p.Any {
			var err error
			p.Any[i], err = canonical(p.Any[i])
			if err != nil {
				return p, err
			}
		}
		if p.Not != nil {
			n, err := canonical(*p.Not)
			if err != nil {
				return p, err
			}
			p.Not = &n
		}
		if p.SoleRoleRead != nil {
			n, err := canonical(*p.SoleRoleRead)
			if err != nil {
				return p, err
			}
			p.SoleRoleRead = &n
		}
		return p, nil
	}
	section := func(in map[string]auth.RowPolicies) (map[string]auth.RowPolicies, error) {
		if in == nil {
			return nil, nil
		}
		out := map[string]auth.RowPolicies{}
		for name, policies := range in {
			ops := auth.RowPolicies{}
			for op, p := range policies {
				n, err := canonical(p)
				if err != nil {
					return nil, err
				}
				ops[op] = n
			}
			out[name] = ops
		}
		return out, nil
	}
	var out auth.RowAccess
	var err error
	if out.Catalogs, err = section(in.Catalogs); err != nil {
		return out, err
	}
	if out.Documents, err = section(in.Documents); err != nil {
		return out, err
	}
	if out.Registers, err = section(in.Registers); err != nil {
		return out, err
	}
	out.InfoRegs, err = section(in.InfoRegs)
	return out, err
}
