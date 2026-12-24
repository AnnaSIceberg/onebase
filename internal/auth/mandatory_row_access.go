package auth

import "strings"

// PickerReadScope is a trusted, read-only document button policy. It never
// grants object permissions or changes the write policy.
type PickerReadScope struct {
	// Opt in to the choice read policy inside this document's save hooks only.
	// Requires a role from BOTH Roles and SaveHookRoles.
	SaveHookRoles []string  `yaml:"save_hook_roles,omitempty"`
	LabelColumn   string    `yaml:"label_column"`
	Document      string    `yaml:"document"`
	Form          string    `yaml:"form"`
	Button        string    `yaml:"button"`
	Field         string    `yaml:"field"`
	Value         string    `yaml:"value"`
	Roles         []string  `yaml:"roles"`
	List          RowAccess `yaml:"list"`
	Choice        RowAccess `yaml:"choice"`
}

// AllowsActor checks the same role intersection for the picker, selected labels
// and (when enabled) server-side save checks.
func (s PickerReadScope) AllowsActor(u *User) bool {
	return u != nil && u.HasAnyRole(s.Roles) && (len(s.SaveHookRoles) == 0 || u.HasAnyRole(s.SaveHookRoles))
}

// MandatoryRowAccess limits records after permissions from all roles are
// combined. An unrestricted grant from another role does not widen this scope.
type MandatoryRowAccess struct {
	ReportReads []ReportReadScope `yaml:"report_reads,omitempty"`
	PickerReads []PickerReadScope `yaml:"picker_reads,omitempty"`
	Enabled     *bool             `yaml:"enabled,omitempty"`
	ExceptRoles []string          `yaml:"except_roles,omitempty"`
	ServiceFlag *UserCardSource   `yaml:"service_flag,omitempty"`
	Rules       RowAccess         `yaml:"rules"`
	Login       *CardLoginRule    `yaml:"login,omitempty"`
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

// ReportReadScope binds row rules to an exact built-in query, never its renderer.
type ReportReadScope struct {
	Report      string    `yaml:"report"`
	QuerySHA256 string    `yaml:"query_sha256"`
	Roles       []string  `yaml:"roles"`
	Rules       RowAccess `yaml:"rules"`
}
