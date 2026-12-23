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
type mandatoryReadEnforcementKey struct{}

// WithMandatoryReadEnforcement opts a trusted report into project row scope
// for the listed roles, including roles exempt in ordinary application use.
func WithMandatoryReadEnforcement(ctx context.Context, roles []string) context.Context {
	user := auth.UserFromContext(ctx)
	if user == nil || user.IsAdmin || user.ID == "" || !user.HasAnyRole(roles) {
		if ctx.Value(mandatoryReadEnforcementKey{}) != nil {
			return context.WithValue(ctx, mandatoryReadEnforcementKey{}, "")
		}
		return ctx
	}
	return context.WithValue(ctx, mandatoryReadEnforcementKey{}, user.ID)
}

func mandatoryReadEnforced(ctx context.Context, u *auth.User) bool {
	if ctx == nil || u == nil || u.IsAdmin {
		return false
	}
	id, _ := ctx.Value(mandatoryReadEnforcementKey{}).(string)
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

// HasMandatoryRowPolicyInContext includes the report scope of the current actor.
func HasMandatoryRowPolicyInContext(ctx context.Context, u *auth.User, lookup EntityLookup, kind, entity, op string) bool {
	config := mandatoryRowAccess(lookup)
	enforced := op == "read" && config.IsEnabled() && mandatoryReadEnforced(ctx, u)
	if !enforced && !config.AppliesTo(u) {
		return false
	}
	_, ok := configuredMandatoryPolicy(config, u, kind, entity, op, enforced)
	return ok
}

func configuredMandatoryPolicy(config *auth.MandatoryRowAccess, u *auth.User, kind, entity, op string, enforced bool) (auth.RowPolicy, bool) {
	if !enforced && kind == "catalog" && op == "read" && u != nil {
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
	if config.IsEnabled() && mandatoryReadEnforced(ctx, u) {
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
	result, err := readUserCardSource(ctx, dc.Resolver, desc, u.ID)
	if err != nil {
		return false, rowSourceError{cause: err}
	}
	value, _ := result.Value.(bool)
	return result.Available && value, nil
}

type pickerReadKey struct{}
type pickerRead struct {
	actor string
	rules auth.RowAccess
}

// WithPickerReadScope narrows the lifetime to one trusted handler invocation.
// Binding to the actual actor also prevents inheritance by another user.
func WithPickerReadScope(ctx context.Context, rules auth.RowAccess) context.Context {
	u := auth.UserFromContext(ctx)
	if u == nil || u.ID == "" || u.IsAdmin || rules.IsZero() {
		return ctx
	}
	return context.WithValue(storage.ReadOnlyContext(ctx), pickerReadKey{}, pickerRead{u.ID, rules})
}

type saveReadKey struct{}

// WithDocumentHookReads binds the trusted configuration to this actor and
// operation. A nested save must qualify independently. No write policy changes.
func WithDocumentHookReads(ctx context.Context, cfg *auth.MandatoryRowAccess, entity *metadata.Entity, fields map[string]any) context.Context {
	if _, ok := ctx.Value(saveReadKey{}).(pickerRead); ok {
		ctx = context.WithValue(ctx, saveReadKey{}, pickerRead{})
	}
	u := auth.UserFromContext(ctx)
	if entity == nil || entity.Kind != metadata.KindDocument || !cfg.AppliesTo(u) || u.ID == "" {
		return ctx
	}
	for _, scope := range cfg.PickerReads {
		if len(scope.SaveHookRoles) == 0 || scope.Document != entity.Name || scope.Field == "" || scope.Value == "" ||
			!scope.AllowsActor(u) || scope.Choice.IsZero() {
			continue
		}
		// Managed submissions use normalized field names. Reject conflicting aliases.
		matched := false
		for key, value := range fields {
			if strings.EqualFold(key, scope.Field) {
				if value == nil || fmt.Sprint(value) != scope.Value {
					return ctx
				}
				matched = true
			}
		}
		if matched {
			return context.WithValue(ctx, saveReadKey{}, pickerRead{u.ID, scope.Choice})
		}
	}
	return ctx
}

func applyMandatoryRowAccess(ctx context.Context, u *auth.User, kind, entity, op string, meta *metadata.Entity, dc DecisionContext, base Decision) (Decision, error) {
	config := mandatoryRowAccess(dc.Lookup)
	if !config.IsEnabled() {
		return base, nil
	}
	enforced := op == "read" && mandatoryReadEnforced(ctx, u)
	// Preserve the scope for fixed-query sources without an ordinary grant.
	if !enforced && op == "read" && mandatoryReadExcepted(ctx, u) && u.Has(kind, entity, op) {
		return base, nil
	}
	policy, ok := configuredMandatoryPolicy(config, u, kind, entity, op, enforced)
	if !ok {
		return base, nil
	}
	if !enforced {
		applies, err := mandatoryRowAccessApplies(ctx, u, config, dc)
		if err != nil {
			return Decision{}, err
		}
		if !applies {
			return base, nil
		}
	}
	if !enforced && op == "read" && (kind == "catalog" || kind == "register" || kind == "inforeg") && u != nil && u.Has(kind, entity, op) {
		scope, ok := ctx.Value(pickerReadKey{}).(pickerRead)
		if !ok {
			scope, ok = ctx.Value(saveReadKey{}).(pickerRead)
		}
		if ok && scope.actor != "" && scope.actor == u.ID {
			if rule, found := scope.rules.Policy(kind, entity, op); found {
				policy = rule
			}
		}
	}
	prepared, missing, err := prepareCardPolicy(ctx, policy, u, meta, dc, false)
	if err != nil {
		return Decision{}, err
	}
	predicate := storage.Predicate{Deny: true}
	if !missing {
		compiled, err := compilePolicy(prepared, u, meta, dc.Lookup, rowLinkCompiler(ctx, u, dc, meta, op, false))
		if err != nil {
			return Decision{}, err
		}
		predicate = compiled
	}
	if base.Predicate != nil {
		predicate = storage.Predicate{All: []storage.Predicate{*base.Predicate, predicate}}
	}
	return Decision{Allowed: true, Predicate: &predicate}, nil
}
