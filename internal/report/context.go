package report

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
	"gopkg.in/yaml.v3"
)

// This flag selects a narrower predicate inside an already guarded report.
// It never grants access to a source or replaces fixed_query_scope_exception.
const fixedScopeRolePrefix = "fixed_query_scope_role:"

// ParamContext selects exactly one server-owned scalar. user_card uses the
// unique, non-deleted catalog card linked by reference:_users to the actor ID.
type ParamContext struct {
	User           string               `yaml:"user,omitempty"`
	UserCard       *auth.UserCardSource `yaml:"user_card,omitempty"`
	CatalogName    *CatalogNameSource   `yaml:"catalog_name,omitempty"`
	InfoRegMaxDate string               `yaml:"inforeg_max_date,omitempty"`
}

// CatalogNameSource identifies an existing catalog element by its configured name.
type CatalogNameSource struct {
	Catalog      string `yaml:"catalog"`
	Name         string `yaml:"name"`
	AllowMissing bool   `yaml:"allow_missing,omitempty"`
	FolderCode   string `yaml:"folder_code,omitempty"`
}

type catalogNameReader interface {
	ReadCatalogNameReference(context.Context, *metadata.Entity, string) (uuid.UUID, int, error)
}

type catalogSubtreeReader interface {
	ReadCatalogSubtree(context.Context, *metadata.Entity, string, string) ([]any, error)
}

func (p *Param) UnmarshalYAML(n *yaml.Node) error {
	type plain Param
	if err := n.Decode((*plain)(p)); err != nil {
		return err
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == "context" && p.Context == nil {
			return fmt.Errorf("report context cannot be null")
		}
	}
	return nil
}

func (c *ParamContext) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode || len(n.Content) != 2 {
		return fmt.Errorf("report context requires exactly one user, user_card, catalog_name or inforeg_max_date source")
	}
	key := n.Content[0].Value
	switch key {
	case "user", "user_card":
	case "inforeg_max_date":
		if n.Content[1].Tag != "!!str" || strings.TrimSpace(n.Content[1].Value) == "" {
			return fmt.Errorf("inforeg_max_date requires a register name")
		}
	case "catalog_name":
		source := n.Content[1]
		if source.Kind != yaml.MappingNode {
			return fmt.Errorf("catalog_name requires catalog and name")
		}
		for i := 0; i < len(source.Content); i += 2 {
			switch field := source.Content[i].Value; field {
			case "catalog", "name":
			case "folder_code":
				if source.Content[i+1].Tag != "!!str" || strings.TrimSpace(source.Content[i+1].Value) == "" {
					return fmt.Errorf("catalog_name folder_code requires a nonempty string")
				}
			case "allow_missing":
				if source.Content[i+1].Tag != "!!bool" {
					return fmt.Errorf("catalog_name allow_missing must be a boolean")
				}
			default:
				return fmt.Errorf("unknown catalog_name field %q", field)
			}
		}
	default:
		return fmt.Errorf("unknown report context source %q", key)
	}
	type plain ParamContext
	if err := n.Decode((*plain)(c)); err != nil {
		return err
	}
	if source := c.CatalogName; source != nil &&
		(strings.TrimSpace(source.Catalog) == "" || strings.TrimSpace(source.Name) == "") {
		return fmt.Errorf("catalog_name requires catalog and name")
	}
	if c.User == "" && c.UserCard == nil && c.CatalogName == nil && c.InfoRegMaxDate == "" {
		return fmt.Errorf("empty report context source")
	}
	return nil
}

var ErrContextUnavailable = errors.New("report context is unavailable for the current user")

func contextDescriptor(p Param, lookup access.EntityLookup) (storage.UserCardDescriptor, error) {
	c := p.Context
	if c == nil {
		return storage.UserCardDescriptor{}, nil
	}
	if p.Name == "" || p.Default != "" || p.PeriodEnd || len(p.Options) != 0 {
		return storage.UserCardDescriptor{}, fmt.Errorf("context parameter requires a name and cannot use default, period_end or options")
	}
	if c.InfoRegMaxDate != "" {
		if c.User != "" || c.UserCard != nil || c.CatalogName != nil {
			return storage.UserCardDescriptor{}, fmt.Errorf("inforeg_max_date cannot be combined with another context source")
		}
		_, err := reportDateRegister(p, lookup)
		return storage.UserCardDescriptor{}, err
	}
	if c.CatalogName != nil {
		if c.User != "" || c.UserCard != nil {
			return storage.UserCardDescriptor{}, fmt.Errorf("catalog_name cannot be combined with another context source")
		}
		_, err := catalogNameDescriptor(p, lookup)
		return storage.UserCardDescriptor{}, err
	}
	if (c.User != "") == (c.UserCard != nil) {
		return storage.UserCardDescriptor{}, fmt.Errorf("choose exactly one context source")
	}
	if c.User != "" {
		if role, ok := strings.CutPrefix(c.User, fixedScopeRolePrefix); ok {
			if p.Type != "bool" || strings.TrimSpace(role) == "" || strings.TrimSpace(role) != role {
				return storage.UserCardDescriptor{}, fmt.Errorf("fixed query scope role requires a role name and a bool parameter")
			}
			return storage.UserCardDescriptor{}, nil
		}
		if c.User == "fixed_query_scope_exception" {
			if p.Type != "bool" {
				return storage.UserCardDescriptor{}, fmt.Errorf("context user fixed_query_scope_exception requires type bool")
			}
			return storage.UserCardDescriptor{}, nil
		}
		if c.User == "mandatory_row_access" {
			if p.Type != "bool" {
				return storage.UserCardDescriptor{}, fmt.Errorf("context user mandatory_row_access requires type bool")
			}
			return storage.UserCardDescriptor{}, nil
		}
		if c.User != "id" && c.User != "login" {
			return storage.UserCardDescriptor{}, fmt.Errorf("context user must be id, login or mandatory_row_access")
		}
		if p.Type != "string" && (c.User != "id" || p.Type != "reference:_users") {
			return storage.UserCardDescriptor{}, fmt.Errorf("context user source has incompatible parameter type %q", p.Type)
		}
		return storage.UserCardDescriptor{}, nil
	}
	desc, err := access.ScalarUserCardDescriptor(c.UserCard, lookup)
	if err != nil {
		return desc, err
	}
	if !strings.EqualFold(p.Type, string(desc.Field.Type)) {
		return desc, fmt.Errorf("context parameter type must match user_card field type")
	}
	return desc, nil
}

func catalogNameDescriptor(p Param, lookup access.EntityLookup) (*metadata.Entity, error) {
	source := p.Context.CatalogName
	if lookup == nil || strings.TrimSpace(source.Catalog) == "" || strings.TrimSpace(source.Name) == "" {
		return nil, fmt.Errorf("catalog_name requires catalog and name")
	}
	catalog := lookup.GetEntity(source.Catalog)
	if catalog == nil || catalog.Kind != metadata.KindCatalog || !strings.EqualFold(p.Type, "reference:"+catalog.Name) {
		return nil, fmt.Errorf("catalog_name parameter type must reference the configured catalog")
	}
	if source.FolderCode != "" && !catalog.Hierarchical {
		return nil, fmt.Errorf("catalog_name folder_code requires a hierarchical catalog")
	}
	for _, field := range catalog.Fields {
		if strings.EqualFold(field.Name, "Наименование") && field.Type == metadata.FieldTypeString && field.RefEntity == "" && !field.PII && !field.ReportPII {
			return catalog, nil
		}
	}
	return nil, fmt.Errorf("catalog_name requires a plain Наименование field in the configured catalog")
}

var errCatalogNameUnavailable = errors.New("серверная настройка отчёта недоступна")

// ContextErrorText exposes only the controlled validation failure for a fixed
// catalog name, without leaking storage errors or user-card diagnostics.
func ContextErrorText(err error) string {
	if errors.Is(err, errCatalogNameUnavailable) {
		return err.Error()
	}
	return "report context unavailable"
}

// ValidateContextParams is also used by configcheck, before any report runs.
func ValidateContextParams(rep *Report, lookup access.EntityLookup) error {
	if rep == nil {
		return fmt.Errorf("report is required")
	}
	seen := map[string]bool{}
	for _, p := range rep.Params {
		key := strings.ToLower(p.Name)
		if seen[key] {
			return fmt.Errorf("duplicate report parameter %q", p.Name)
		}
		seen[key] = true
		if p.DefaultPredefined != "" {
			if rep.External {
				return fmt.Errorf("predefined defaults are only available to configuration reports")
			}
			if _, err := predefinedDefaultCatalog(p, lookup); err != nil {
				return fmt.Errorf("parameter %s: %w", p.Name, err)
			}
		}
		if p.DefaultIfUserCard != nil {
			if rep.External {
				return fmt.Errorf("user-card defaults are only available to configuration reports")
			}
			if _, _, _, err := userCardDefaultSource(p, lookup); err != nil {
				return fmt.Errorf("parameter %s: %w", p.Name, err)
			}
		}
		if p.Context == nil {
			continue
		}
		if rep.External {
			return fmt.Errorf("context is only available to configuration reports")
		}
		if _, err := contextDescriptor(p, lookup); err != nil {
			return fmt.Errorf("parameter %s: %w", p.Name, err)
		}
	}
	if len(rep.FixedQueryReadWithoutMandatoryScope) != 0 && (rep.External || !rep.hasFixedQueryScopeGuard()) {
		return fmt.Errorf("fixed query scope exceptions require a built-in report with a fixed_query_scope_exception parameter")
	}
	return nil
}

// ResolveContextParams returns a detached binding map. Client/preset values,
// including case variants, never supply or override a trusted parameter. An
// absent/ambiguous/empty user card fails closed instead of removing the filter.
func ResolveContextParams(ctx context.Context, rep *Report, input map[string]any, lookup access.EntityLookup, reader access.UserCardResolver) (map[string]any, error) {
	out := make(map[string]any, len(input))
	for k, v := range input {
		out[k] = v
	}
	hasContext := false
	for _, p := range rep.Params {
		hasContext = hasContext || p.Context != nil
	}
	if !hasContext {
		return out, nil
	}
	if err := ValidateContextParams(rep, lookup); err != nil {
		return nil, err
	}
	u := auth.UserFromContext(ctx)
	for _, p := range rep.Params {
		if p.Context == nil {
			continue
		}
		if u == nil && (p.Context.InfoRegMaxDate == "" || ctx.Value(sharedReportWorkbookKey{}) == nil) {
			return nil, ErrContextUnavailable
		}
		for k := range out {
			if strings.EqualFold(k, p.Name) {
				delete(out, k)
			}
		}
		var value any
		switch {
		case p.Context.InfoRegMaxDate != "":
			reg, err := reportDateRegister(p, lookup)
			dateReader, ok := reader.(reportSharedDateReader)
			if err != nil || !ok || (u != nil && !u.Has("inforeg", reg.Name, "read")) {
				return nil, ErrContextUnavailable
			}
			last, err := dateReader.ReadReportSharedMaxDate(ctx, reg)
			if err != nil {
				return nil, ErrContextUnavailable
			}
			if last != nil {
				value = *last
			}
		case p.Context.CatalogName != nil:
			catalog, err := catalogNameDescriptor(p, lookup)
			if err != nil {
				return nil, ErrContextUnavailable
			}
			source := p.Context.CatalogName
			if source.FolderCode != "" {
				subtree, ok := reader.(catalogSubtreeReader)
				if !ok || !u.Has("catalog", catalog.Name, "read") {
					return nil, ErrContextUnavailable
				}
				ids, err := subtree.ReadCatalogSubtree(ctx, catalog, source.Name, source.FolderCode)
				if err != nil || (len(ids) == 0 && !source.AllowMissing) {
					return nil, ErrContextUnavailable
				}
				value = ids
				break
			}
			catalogReader, ok := reader.(catalogNameReader)
			if !ok {
				return nil, ErrContextUnavailable
			}
			id, count, err := catalogReader.ReadCatalogNameReference(ctx, catalog, source.Name)
			if err != nil {
				return nil, ErrContextUnavailable
			}
			if count == 0 && source.AllowMissing {
				// SQL NULL leaves an equality join unmatched, including prices
				// whose type itself is missing. The name source is still trusted.
				break
			}
			if count == 0 {
				return nil, fmt.Errorf("%w: запись для параметра %s не найдена", errCatalogNameUnavailable, p.Name)
			}
			if count != 1 {
				return nil, fmt.Errorf("%w: для параметра %s найдено несколько записей", errCatalogNameUnavailable, p.Name)
			}
			if id == uuid.Nil {
				return nil, ErrContextUnavailable
			}
			value = id.String()
		case p.Context.User == "id":
			id, err := uuid.Parse(u.ID)
			if err != nil || id == uuid.Nil {
				return nil, ErrContextUnavailable
			}
			value = id.String()
		case p.Context.User == "login":
			if strings.TrimSpace(u.Login) == "" {
				return nil, ErrContextUnavailable
			}
			value = u.Login
		case strings.HasPrefix(p.Context.User, fixedScopeRolePrefix):
			role := strings.TrimPrefix(p.Context.User, fixedScopeRolePrefix)
			_, declared := rep.FixedQueryReadWithoutMandatoryScope[role]
			if !declared || rep.External || !rep.hasFixedQueryScopeGuard() {
				return nil, ErrContextUnavailable
			}
			value = u.HasAnyRole([]string{role})
		case p.Context.User == "fixed_query_scope_exception":
			value = len(rep.fixedQueryScopeExceptions(u)) != 0
		case p.Context.User == "mandatory_row_access":
			applies, err := access.MandatoryRowAccessApplies(ctx, u, access.DecisionContext{Lookup: lookup, Resolver: reader})
			if err != nil {
				return nil, ErrContextUnavailable
			}
			value = applies
		default:
			if reader == nil {
				return nil, ErrContextUnavailable
			}
			desc, err := contextDescriptor(p, lookup)
			if err != nil {
				return nil, err
			}
			card, err := reader.ReadUserCardSource(ctx, desc, u.ID)
			if err != nil || !card.Available || card.Value == nil {
				return nil, ErrContextUnavailable
			}
			value = card.Value
		}
		out[p.Name] = value
	}
	return out, nil
}

// InputParams returns parameters represented in the report form.
func (r *Report) InputParams() []Param {
	out := make([]Param, 0, len(r.Params))
	for _, p := range r.Params {
		if p.Context == nil && !p.DefaultOnRun {
			out = append(out, p)
		}
	}
	return out
}
