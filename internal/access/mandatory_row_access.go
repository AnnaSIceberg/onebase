package access

import (
	"context"
	"fmt"
	"strings"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

type mandatoryReadExceptionKey struct{}
type mandatoryReadScopeKey struct{}

// WithMandatoryReadScope applies regular mandatory row-read rules in a
// trusted report for roles normally exempt from that scope.
func WithMandatoryReadScope(ctx context.Context, roles []string) context.Context {
	user := auth.UserFromContext(ctx)
	if user != nil && !user.IsAdmin && user.ID != "" && user.HasAnyRole(roles) {
		return context.WithValue(ctx, mandatoryReadScopeKey{}, user.ID)
	}
	return ctx
}

func mandatoryReadScopeRequired(ctx context.Context, u *auth.User) bool {
	if ctx == nil || u == nil {
		return false
	}
	id, _ := ctx.Value(mandatoryReadScopeKey{}).(string)
	return id != "" && id == u.ID
}

// WithMandatoryReadException applies a trusted configuration entry point's
// exception to the current actor. Ordinary ACL and row rules still apply.
func WithMandatoryReadException(ctx context.Context, roles []string) context.Context {
	user := auth.UserFromContext(ctx)
	if user == nil || user.IsAdmin || user.ID == "" || !user.HasAnyRole(roles) {
		if ctx.Value(mandatoryReadExceptionKey{}) != nil {
			return context.WithValue(ctx, mandatoryReadExceptionKey{}, "")
		}
		return ctx
	}
	return context.WithValue(ctx, mandatoryReadExceptionKey{}, user.ID)
}

func mandatoryReadExcepted(ctx context.Context, u *auth.User) bool {
	if ctx == nil || u == nil {
		return false
	}
	id, _ := ctx.Value(mandatoryReadExceptionKey{}).(string)
	return id != "" && id == u.ID
}

func mandatoryRowAccess(lookup EntityLookup) *auth.MandatoryRowAccess {
	if provider, ok := lookup.(interface {
		MandatoryRowAccess() *auth.MandatoryRowAccess
	}); ok {
		return provider.MandatoryRowAccess()
	}
	return nil
}

func HasMandatoryRowPolicy(u *auth.User, lookup EntityLookup, kind, entity, op string) bool {
	return HasMandatoryRowPolicyInContext(context.Background(), u, lookup, kind, entity, op)
}

// HasMandatoryRowPolicyInContext includes an explicit report's read scope.
func HasMandatoryRowPolicyInContext(ctx context.Context, u *auth.User, lookup EntityLookup, kind, entity, op string) bool {
	config := mandatoryRowAccess(lookup)
	scopeRequired := op == "read" && config.IsEnabled() && mandatoryReadScopeRequired(ctx, u)
	if !scopeRequired && !config.AppliesTo(u) {
		return false
	}
	_, ok := configuredMandatoryPolicy(config, u, kind, entity, op)
	return ok
}

func configuredMandatoryPolicy(config *auth.MandatoryRowAccess, u *auth.User, kind, entity, op string) (auth.RowPolicy, bool) {
	if kind == "catalog" && op == "read" && u != nil {
		for _, name := range config.CatalogReadExceptRoles[entity] {
			for _, role := range u.Roles {
				if role != nil && strings.EqualFold(role.Name, name) && auth.PermissionHas(role.Permissions, kind, entity, op) {
					return auth.RowPolicy{}, false
				}
			}
		}
	}
	return config.Rules.Policy(kind, entity, op)
}

// MandatoryRowAccessApplies reports whether the actor is subject to the
// configured mandatory scope, including the live service-card exception.
func MandatoryRowAccessApplies(ctx context.Context, u *auth.User, dc DecisionContext) (bool, error) {
	config := mandatoryRowAccess(dc.Lookup)
	if config.IsEnabled() && mandatoryReadScopeRequired(ctx, u) {
		return true, nil
	}
	if mandatoryReadExcepted(ctx, u) {
		return false, nil
	}
	return mandatoryRowAccessApplies(ctx, u, config, dc)
}

func mandatoryRowAccessApplies(ctx context.Context, u *auth.User, config *auth.MandatoryRowAccess, dc DecisionContext) (bool, error) {
	if !config.AppliesTo(u) {
		return false, nil
	}
	exempt, err := serviceAccount(ctx, u, config.ServiceFlag, dc)
	return !exempt && err == nil, err
}

func serviceAccount(ctx context.Context, u *auth.User, src *auth.UserCardSource, dc DecisionContext) (bool, error) {
	if src == nil {
		return false, nil
	}
	desc, err := selectUserCardDescriptor(src, dc.Lookup)
	if err != nil {
		return false, err
	}
	if desc.TablePart != nil || desc.Field.Type != metadata.FieldTypeBool {
		return false, fmt.Errorf("service_flag must resolve to a boolean user_card field")
	}
	if dc.Resolver == nil {
		return false, fmt.Errorf("service_flag requires a runtime resolver")
	}
	result, err := dc.Resolver.ReadUserCardSource(ctx, desc, u.ID)
	if err != nil {
		return false, rowSourceError{cause: err}
	}
	value, _ := result.Value.(bool)
	return result.Available && value, nil
}

func applyMandatoryRowAccess(ctx context.Context, u *auth.User, kind, entity, op string, meta *metadata.Entity, dc DecisionContext, base Decision) (Decision, error) {
	// Query guards can call this helper for a source without ordinary read
	// permission. Keep the mandatory predicate for those sources.
	scopeRequired := op == "read" && mandatoryReadScopeRequired(ctx, u)
	if !scopeRequired && op == "read" && mandatoryReadExcepted(ctx, u) && u.Has(kind, entity, op) {
		return base, nil
	}
	config := mandatoryRowAccess(dc.Lookup)
	if config == nil {
		return base, nil
	}
	policy, ok := configuredMandatoryPolicy(config, u, kind, entity, op)
	if !ok {
		return base, nil
	}
	if !scopeRequired || !config.IsEnabled() {
		applies, err := mandatoryRowAccessApplies(ctx, u, config, dc)
		if err != nil {
			return Decision{}, err
		}
		if !applies {
			return base, nil
		}
	}
	prepared, missing, err := prepareCardPolicy(ctx, policy, u, meta, dc, false)
	if err != nil {
		return Decision{}, err
	}
	predicate := storage.Predicate{Deny: true}
	if !missing {
		predicate, err = compilePolicy(prepared, u, meta, dc.Lookup, rowLinkCompiler(ctx, u, dc, meta, op, false))
		if err != nil {
			return Decision{}, err
		}
	}
	if base.Predicate != nil {
		predicate = storage.Predicate{All: []storage.Predicate{*base.Predicate, predicate}}
	}
	return Decision{Allowed: true, Predicate: &predicate}, nil
}
