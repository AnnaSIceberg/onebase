package metadata

// RoleOverride changes a widget for matching users.
// Explicit exclusions win over include_admin. Entries apply in document order.
type RoleOverride struct {
	Roles        []string `yaml:"roles,omitempty"`
	ExceptRoles  []string `yaml:"except_roles,omitempty"`
	IncludeAdmin bool     `yaml:"include_admin,omitempty"`
	Background   *string  `yaml:"background,omitempty"`
	Visible      *bool    `yaml:"visible,omitempty"`
	// QueryParams fixes literal widget parameters after browser filters are applied.
	QueryParams map[string]string `yaml:"query_params,omitempty"`
}
