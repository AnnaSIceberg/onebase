package access

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"sort"
	"strconv"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/storage"
)

// MandatoryRowSnapshot binds a saved result to the current user-card inputs of
// mandatory read policies. Resolve them before building a result and again
// before serving it, even if the login session and roles stayed the same.
func MandatoryRowSnapshot(ctx context.Context, u *auth.User, lookup EntityLookup, resolver UserCardResolver) ([32]byte, error) {
	var zero [32]byte
	p := mandatoryRowAccess(lookup)
	if !p.AppliesTo(u) || p.Rules.IsZero() {
		return zero, nil
	}
	exempt, err := serviceAccount(ctx, u, p.ServiceFlag, DecisionContext{Lookup: lookup, Resolver: resolver})
	if err != nil {
		return zero, err
	}
	if exempt {
		return sha256.Sum256([]byte("service account")), nil
	}

	sources := make(map[string]auth.UserCardSource)
	var addSources func(auth.RowPolicy)
	addSources = func(policy auth.RowPolicy) {
		if policy.ReferenceWhere != nil {
			addSources(*policy.ReferenceWhere)
		}
		if policy.TablePart != nil && policy.TablePart.Where != nil {
			addSources(*policy.TablePart.Where)
		}
		if src := policy.Value.UserCard; src != nil {
			key := src.Catalog + "\x00" + src.AccountField + "\x00" + src.Field + "\x00" + src.TablePart + "\x00" + src.Column + "\x00" + strconv.FormatBool(src.FallbackToReference)
			if latest := src.LatestInfoRegister; latest != nil {
				key += "\x00" + latest.Name + "\x00" + latest.Dimension + "\x00" + latest.Field
			}
			if src.AllowEmpty {
				key += "\x00allow_empty"
			}
			sources[key] = *src
		}
		for _, child := range policy.All {
			addSources(child)
		}
		for _, child := range policy.Any {
			addSources(child)
		}
		if policy.Not != nil {
			addSources(*policy.Not)
		}
		if policy.SoleRoleRead != nil {
			addSources(*policy.SoleRoleRead)
		}
	}
	for _, objects := range []map[string]auth.RowPolicies{p.Rules.Catalogs, p.Rules.Documents, p.Rules.Registers, p.Rules.InfoRegs} {
		for _, policies := range objects {
			if read, ok := policies.Resolve("read"); ok {
				addSources(read)
			}
		}
	}
	keys := make([]string, 0, len(sources))
	for key := range sources {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	digest := sha256.New()
	encode := json.NewEncoder(digest)
	for _, key := range keys {
		src := sources[key]
		desc, err := selectUserCardDescriptor(&src, lookup)
		if err != nil {
			return zero, err
		}
		value, err := resolver.ReadUserCardSource(ctx, desc, u.ID)
		if err != nil {
			return zero, rowSourceError{cause: err}
		}
		if err := encode.Encode(struct {
			Source string
			Value  storage.UserCardValue
		}{key, value}); err != nil {
			return zero, err
		}
	}
	var result [32]byte
	copy(result[:], digest.Sum(nil))
	return result, nil
}
