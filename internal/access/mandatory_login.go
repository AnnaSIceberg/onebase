package access

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ivantit66/onebase/internal/auth"
)

type LoginConstantReader interface {
	GetConstant(context.Context, string) (any, error)
}

type LoginRoleReader interface {
	GetRolesForUser(context.Context, string) ([]*auth.Role, error)
}

func CheckMandatoryLogin(ctx context.Context, u *auth.User, dc DecisionContext, constants LoginConstantReader, roles LoginRoleReader) (string, error) {
	config := mandatoryRowAccess(dc.Lookup)
	if config.ExemptByRole(u) || config.Login == nil {
		return "", nil
	}
	rule := config.Login
	value, err := constants.GetConstant(ctx, rule.EnabledConstant)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if value != true && value != "true" {
		return "", nil
	}
	// Password authentication reads the identity before loading role grants.
	// Resolve exemptions only for an enabled login rule.
	if len(config.ExceptRoles) > 0 {
		assigned, err := roles.GetRolesForUser(ctx, u.ID)
		if err != nil {
			return "", err
		}
		actor := *u
		actor.Roles = assigned
		if config.ExemptByRole(&actor) {
			return "", nil
		}
	}
	exempt, err := serviceAccount(ctx, u, config.ServiceFlag, dc)
	if err != nil || exempt {
		return "", err
	}
	desc, err := selectUserCardDescriptor(&rule.Required, dc.Lookup)
	if err != nil {
		return "", err
	}
	if desc.TablePart == nil || dc.Resolver == nil || rule.Message == "" {
		return "", fmt.Errorf("invalid mandatory login rule")
	}
	result, err := dc.Resolver.ReadUserCardSource(ctx, desc, u.ID)
	if err != nil || (result.Available && len(result.Values) != 0) {
		return "", err
	}
	return rule.Message, nil
}
