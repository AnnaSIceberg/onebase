package auth

import "strings"

// MandatoryRowAccess limits records after permissions from all roles are
// combined. An unrestricted grant from another role does not widen this scope.
type MandatoryRowAccess struct {
	ExceptRoles []string        `yaml:"except_roles,omitempty"`
	ServiceFlag *UserCardSource `yaml:"service_flag,omitempty"`
	Rules       RowAccess       `yaml:"rules"`
	Login       *CardLoginRule  `yaml:"login,omitempty"`
}

func (p *MandatoryRowAccess) AppliesTo(u *User) bool {
	if p == nil || u == nil || u.IsAdmin {
		return false
	}
	for _, role := range u.Roles {
		if role == nil {
			continue
		}
		for _, exempt := range p.ExceptRoles {
			if strings.EqualFold(role.Name, exempt) {
				return false
			}
		}
	}
	return true
}

type CardLoginRule struct {
	EnabledConstant string         `yaml:"enabled_constant"`
	Required        UserCardSource `yaml:"required"`
	Message         string         `yaml:"message"`
}
