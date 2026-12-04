package auth

import "strings"

// MandatoryRowAccess limits records after permissions from all roles are
// combined. An unrestricted grant from another role does not widen this scope.
type MandatoryRowAccess struct {
	Enabled     *bool           `yaml:"enabled,omitempty"`
	ExceptRoles []string        `yaml:"except_roles,omitempty"`
	ServiceFlag *UserCardSource `yaml:"service_flag,omitempty"`
	Rules       RowAccess       `yaml:"rules"`
	Login       *CardLoginRule  `yaml:"login,omitempty"`
	// CatalogReadExceptRoles skips the project scope for the specified catalog
	// reads. The named role must grant read access in its ordinary permissions.
	CatalogReadExceptRoles map[string][]string `yaml:"catalog_read_except_roles,omitempty"`
}

// IsEnabled preserves the active policy for configurations that omit the switch.
func (p *MandatoryRowAccess) IsEnabled() bool {
	return p != nil && (p.Enabled == nil || *p.Enabled)
}

func (p *MandatoryRowAccess) AppliesTo(u *User) bool {
	return p.IsEnabled() && !p.ExemptByRole(u)
}

// ExemptByRole is also used by the independent login rule.
func (p *MandatoryRowAccess) ExemptByRole(u *User) bool {
	if p == nil || u == nil || u.IsAdmin {
		return true
	}
	for _, role := range u.Roles {
		if role == nil {
			continue
		}
		for _, exempt := range p.ExceptRoles {
			if strings.EqualFold(role.Name, exempt) {
				return true
			}
		}
	}
	return false
}

type CardLoginRule struct {
	EnabledConstant string         `yaml:"enabled_constant"`
	Required        UserCardSource `yaml:"required"`
	Message         string         `yaml:"message"`
}
