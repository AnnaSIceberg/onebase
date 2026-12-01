package report

import (
	"strings"

	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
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

// InternalQueryFields returns the protected fields admitted to the built-in
// query's internal calculation. External reports cannot declare this access.
func (r *Report) InternalQueryFields() []string {
	if r.External {
		return nil
	}
	return r.FixedQueryInternalFields
}
