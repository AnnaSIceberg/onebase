package access

import (
	"context"
	"fmt"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

func mandatoryRowAccess(lookup EntityLookup) *auth.MandatoryRowAccess {
	if provider, ok := lookup.(interface {
		MandatoryRowAccess() *auth.MandatoryRowAccess
	}); ok {
		return provider.MandatoryRowAccess()
	}
	return nil
}

func HasMandatoryRowPolicy(u *auth.User, lookup EntityLookup, kind, entity, op string) bool {
	config := mandatoryRowAccess(lookup)
	return config.AppliesTo(u) && config.Rules.HasPolicy(kind, entity, op)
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
	config := mandatoryRowAccess(dc.Lookup)
	if !config.AppliesTo(u) {
		return base, nil
	}
	policy, ok := config.Rules.Policy(kind, entity, op)
	if !ok {
		return base, nil
	}
	exempt, err := serviceAccount(ctx, u, config.ServiceFlag, dc)
	if err != nil {
		return Decision{}, err
	}
	if exempt {
		return base, nil
	}
	prepared, missing, err := prepareCardPolicy(ctx, policy, u, meta, dc, false)
	if err != nil {
		return Decision{}, err
	}
	predicate := storage.Predicate{Deny: true}
	if !missing {
		predicate, err = compilePolicy(prepared, u, meta, dc.Lookup, linkedDocumentCompiler(ctx, u, dc, meta, op, false))
		if err != nil {
			return Decision{}, err
		}
	}
	if base.Predicate != nil {
		predicate = storage.Predicate{All: []storage.Predicate{*base.Predicate, predicate}}
	}
	return Decision{Allowed: true, Predicate: &predicate}, nil
}
