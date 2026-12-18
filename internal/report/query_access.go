package report

import (
	"context"
	"strings"

	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
)

// DeniedFixedQuerySource authorizes only the project's fixed report query.
// Result procedures use their own scope. The caller still enforces report run,
// row predicates and field masking, and never grants object read to the actor.
func (r *Report) DeniedFixedQuerySource(user *auth.User, sources []query.SourceRef) string {
	if r.ResultProc != "" {
		return access.DeniedReadSource(user, sources)
	}
	return r.deniedScopedQuerySource(user, sources, r.FixedQuerySourceRead)
}

// AllowsScopedDocumentChoice checks the fixed report's document grant. The
// caller still applies mandatory row access before accepting a selection.
func (r *Report) AllowsScopedDocumentChoice(user *auth.User, lookup access.EntityLookup, p Param, target *metadata.Entity) bool {
	if r == nil || r.External || user == nil || target == nil || target.Kind != metadata.KindDocument ||
		p.FormReferenceChoice == "" || p.Type != "reference:"+target.Name ||
		!user.Has("report", r.Name, "run") ||
		!access.HasMandatoryRowPolicy(user, lookup, string(target.Kind), target.Name, "read") {
		return false
	}
	return r.DeniedFixedQuerySource(user, []query.SourceRef{{Kind: string(target.Kind), Name: target.Name}}) == ""
}

// DeniedOutputQuerySource checks compiled, fixed sources for the screen and
// file exports. A renderer receives the rows after row and field checks.
func (r *Report) DeniedOutputQuerySource(user *auth.User, sources []query.SourceRef) string {
	if r.ResultProc == "" {
		return r.DeniedFixedQuerySource(user, sources)
	}
	return r.deniedScopedQuerySource(user, sources, r.RenderedQuerySourceRead)
}

func (r *Report) deniedScopedQuerySource(user *auth.User, sources []query.SourceRef, grants map[string][]string) string {
	if user == nil || user.IsAdmin || r.External || len(grants) == 0 {
		return access.DeniedReadSource(user, sources)
	}
	if !user.Has("report", r.Name, "run") {
		return r.Name
	}

	allowed := make(map[string]bool)
	for role, entries := range grants {
		if user.HasAnyRole([]string{role}) {
			for _, entry := range entries {
				allowed[strings.ToLower(strings.TrimSpace(entry))] = true
			}
		}
	}
	for _, source := range sources {
		key := source.Kind + ":" + source.Name
		if source.TablePart != "" {
			key += "." + source.TablePart
		}
		if !allowed[strings.ToLower(key)] && !user.Has(source.Kind, source.Name, "read") {
			return source.Name
		}
	}
	return ""
}

// FixedQueryCatalogContext applies the trusted base query’s catalog and guarded source rules.
// Only the query compilation receives the context. Catalog read permission, role
// row policy and field masking still apply.
func (r *Report) FixedQueryCatalogContext(ctx context.Context, variant string) context.Context {
	user := auth.UserFromContext(ctx)
	if r.External || r.WithVariantRenderer(variant).ResultProc != "" || strings.TrimSpace(r.Query) == "" ||
		(len(r.FixedQueryCatalogScopeExceptions) == 0 && len(r.FixedQueryReadWithoutMandatoryScope) == 0) || user == nil || user.IsAdmin || !user.Has("report", r.Name, "run") {
		return ctx
	}
	for _, item := range r.Variants {
		if variant != "" && item.Name == variant && strings.TrimSpace(item.Query) != "" {
			return ctx
		}
	}
	sources := r.fixedQueryScopeExceptions(user)
	if sources == nil {
		sources = make(map[string]bool)
	}
	for role, catalogs := range r.FixedQueryCatalogScopeExceptions {
		if !user.HasAnyRole([]string{role}) {
			continue
		}
		for _, name := range catalogs {
			name = strings.TrimSpace(name)
			if name != "" && user.Has("catalog", name, "read") {
				sources["catalog:"+strings.ToLower(name)] = true
			}
		}
	}
	return access.WithQuerySourceMandatoryScopeExceptions(ctx, sources)
}

// InternalQueryFields returns the protected fields admitted to the built-in
// query's internal calculation. External reports cannot declare this access.
func (r *Report) InternalQueryFields() []string {
	if r.External {
		return nil
	}
	return r.FixedQueryInternalFields
}

func (r *Report) fixedQueryScopeExceptions(user *auth.User) map[string]bool {
	if r.External || user == nil || user.IsAdmin || len(r.FixedQueryReadWithoutMandatoryScope) == 0 || !user.Has("report", r.Name, "run") || !r.hasFixedQueryScopeGuard() {
		return nil
	}
	var sources map[string]bool
	for role, entries := range r.FixedQueryReadWithoutMandatoryScope {
		if !user.HasAnyRole([]string{role}) {
			continue
		}
		for _, entry := range entries {
			kind, name, ok := strings.Cut(strings.TrimSpace(entry), ":")
			if !ok || !user.Has(kind, name, "read") {
				continue
			}
			if sources == nil {
				sources = make(map[string]bool)
			}
			sources[strings.ToLower(kind+":"+name)] = true
		}
	}
	return sources
}

func (r *Report) hasFixedQueryScopeGuard() bool {
	for _, p := range r.Params {
		if p.Context != nil && p.Context.User == "fixed_query_scope_exception" && p.Type == "bool" {
			return true
		}
	}
	return false
}
