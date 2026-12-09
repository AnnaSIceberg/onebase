package access

import (
	"context"
	"strings"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
	"github.com/ivantit66/onebase/internal/storage"
)

// QueryRowFilters returns read row-level predicates keyed by query source.
// Object access is still checked by the caller. Mandatory predicates also
// apply to an explicitly granted fixed report source without object read.
func QueryRowFilters(
	u *auth.User,
	entities []*metadata.Entity,
	registers []*metadata.Register,
	infoRegs []*metadata.InfoRegister,
	accountRegs []*metadata.AccountRegister,
) (map[query.SourceRef]*storage.Predicate, error) {
	return QueryRowFiltersWithLookup(u, entities, registers, infoRegs, accountRegs, entitySliceLookup(entities))
}

func QueryRowFiltersWithLookup(
	u *auth.User,
	entities []*metadata.Entity,
	registers []*metadata.Register,
	infoRegs []*metadata.InfoRegister,
	accountRegs []*metadata.AccountRegister,
	lookup EntityLookup,
) (map[query.SourceRef]*storage.Predicate, error) {
	return QueryRowFiltersWithContext(context.Background(), u, entities, registers, infoRegs, accountRegs, DecisionContext{Lookup: lookup})
}

func QueryRowFiltersWithContext(ctx context.Context, u *auth.User, entities []*metadata.Entity, registers []*metadata.Register, infoRegs []*metadata.InfoRegister, accountRegs []*metadata.AccountRegister, dc DecisionContext) (map[query.SourceRef]*storage.Predicate, error) {
	if u == nil || u.IsAdmin {
		return nil, nil
	}
	config := mandatoryRowAccess(dc.Lookup)
	if dc.Resolver != nil && (config.AppliesTo(u) || config.IsEnabled() && mandatoryReadScopeRequired(ctx, u)) {
		dc.Resolver = &queryUserCardResolver{upstream: dc.Resolver, values: make(map[queryUserCardKey]storage.UserCardValue)}
	}
	out := map[query.SourceRef]*storage.Predicate{}
	add := func(kind, name string, meta *metadata.Entity) error {
		dec, err := QuerySourceReadDecision(ctx, u, kind, name, meta, dc)
		if err != nil {
			return err
		}
		if dec.Allowed && !dec.Unrestricted {
			out[query.SourceRef{Kind: kind, Name: name}] = dec.Predicate
		}
		return nil
	}
	for _, e := range entities {
		if e == nil {
			continue
		}
		if err := add(string(e.Kind), e.Name, e); err != nil {
			return nil, err
		}
		for _, part := range e.TableParts {
			filter, err := TablePartReadFilter(ctx, u, part, dc)
			if err != nil {
				return nil, err
			}
			if filter != nil {
				out[query.SourceRef{Kind: string(e.Kind), Name: e.Name, TablePart: part.Name}] = filter
			}
		}
	}
	for _, r := range registers {
		if r != nil {
			if err := add("register", r.Name, storage.RegisterPredicateEntity(r)); err != nil {
				return nil, err
			}
		}
	}
	for _, ir := range infoRegs {
		if ir != nil {
			if err := add("inforeg", ir.Name, storage.InfoRegisterPredicateEntity(ir)); err != nil {
				return nil, err
			}
		}
	}
	for _, ar := range accountRegs {
		if ar != nil {
			if err := add("register", ar.Name, storage.AccountRegisterPredicateEntity(ar)); err != nil {
				return nil, err
			}
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

type querySourceMandatoryScopeKey struct{}

// WithQuerySourceMandatoryScopeExceptions applies only while compiling queries
// for sources individually authorized by the caller.
func WithQuerySourceMandatoryScopeExceptions(ctx context.Context, sources map[string]bool) context.Context {
	if len(sources) == 0 && ctx.Value(querySourceMandatoryScopeKey{}) == nil {
		return ctx
	}
	return context.WithValue(ctx, querySourceMandatoryScopeKey{}, sources)
}

// QuerySourceReadDecision is the row scope for a source whose read access was
// checked by the query or the report-specific reference picker.
func QuerySourceReadDecision(ctx context.Context, u *auth.User, kind, name string, meta *metadata.Entity, dc DecisionContext) (Decision, error) {
	exceptions, _ := ctx.Value(querySourceMandatoryScopeKey{}).(map[string]bool)
	if exceptions[strings.ToLower(kind+":"+name)] {
		return decideRoleAccess(ctx, u, kind, name, "read", meta, dc)
	}
	dec, err := DecideWithContext(ctx, u, kind, name, "read", meta, dc)
	if err != nil || dec.Allowed || !HasMandatoryRowPolicyInContext(ctx, u, dc.Lookup, kind, name, "read") {
		return dec, err
	}
	return applyMandatoryRowAccess(ctx, u, kind, name, "read", meta, dc, Decision{Allowed: true, Unrestricted: true})
}

type entitySliceLookup []*metadata.Entity

func (l entitySliceLookup) GetEntity(name string) *metadata.Entity {
	for _, e := range l {
		if e != nil && strings.EqualFold(e.Name, name) {
			return e
		}
	}
	return nil
}

// DeniedReadSource returns the first query source the user cannot read.
// A nil user means auth is disabled/open deployment; admins pass via User.Has.
func DeniedReadSource(u *auth.User, sources []query.SourceRef) string {
	if u == nil || u.IsAdmin {
		return ""
	}
	for _, src := range sources {
		if !u.Has(src.Kind, src.Name, "read") {
			return src.Name
		}
	}
	return ""
}

// Scope lookups are reused during one query compilation. Each request sees
// fresh card data, including a revocation made since the previous request.
type queryUserCardKey struct {
	user, account, field                                               string
	card                                                               *metadata.Entity
	part                                                               *metadata.TablePart
	columnPath, catalogMatch                                           string
	fallbackToReference, allowEmpty, uniqueProjectedValue, completeSet bool
	latest                                                             *metadata.InfoRegister
}

type queryUserCardResolver struct {
	upstream UserCardResolver
	values   map[queryUserCardKey]storage.UserCardValue
}

func (r *queryUserCardResolver) ReadUserCardSource(ctx context.Context, desc storage.UserCardDescriptor, user string) (storage.UserCardValue, error) {
	key := queryUserCardKey{
		user: user, card: desc.Catalog, account: desc.AccountField.Name, field: desc.Field.Name, part: desc.TablePart,
		columnPath: desc.ColumnPath(), catalogMatch: desc.CatalogMatchKey(), fallbackToReference: desc.FallbackToReference, allowEmpty: desc.AllowEmpty, uniqueProjectedValue: desc.UniqueProjectedValue, completeSet: desc.CompleteSet,
		latest: desc.LatestInfoRegister,
	}
	if got, ok := r.values[key]; ok {
		return got, nil
	}
	got, err := r.upstream.ReadUserCardSource(ctx, desc, user)
	if err == nil {
		r.values[key] = got
	}
	return got, err
}
