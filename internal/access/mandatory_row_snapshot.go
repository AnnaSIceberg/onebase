package access

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"sort"
	"sync"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

type userCardSnapshotKey struct{}

// WithUserCardSnapshot pins user-card reads to one operation. Use the context
// both to fingerprint the authorization inputs and to build the result.
func WithUserCardSnapshot(ctx context.Context, resolver UserCardResolver) context.Context {
	return context.WithValue(ctx, userCardSnapshotKey{}, &cachedUserCardResolver{
		upstream: resolver,
		values:   make(map[userCardCacheKey]storage.UserCardValue),
	})
}

func readUserCardSource(ctx context.Context, resolver UserCardResolver, desc storage.UserCardDescriptor, userID string) (storage.UserCardValue, error) {
	if snapshot, ok := ctx.Value(userCardSnapshotKey{}).(*cachedUserCardResolver); ok {
		resolver = snapshot
	}
	return resolver.ReadUserCardSource(ctx, desc, userID)
}

// MandatoryRowSnapshot binds a saved result to the current user-card inputs of
// mandatory read policies. Resolve them before building a result and again
// before serving it, even if the login session and roles stayed the same.
func MandatoryRowSnapshot(ctx context.Context, u *auth.User, lookup EntityLookup, resolver UserCardResolver) ([32]byte, error) {
	var zero [32]byte
	p := mandatoryRowAccess(lookup)
	scopeRequired := p.IsEnabled() && mandatoryReadEnforced(ctx, u)
	if (!scopeRequired && !p.AppliesTo(u)) || p.Rules.IsZero() {
		return zero, nil
	}
	if !scopeRequired {
		exempt, err := serviceAccount(ctx, u, p.ServiceFlag, DecisionContext{Lookup: lookup, Resolver: resolver})
		if err != nil {
			return zero, err
		}
		if exempt {
			return sha256.Sum256([]byte("service account")), nil
		}
	}

	sources := make(map[string]auth.UserCardSource)
	var addSources func(auth.RowPolicy)
	addSources = func(policy auth.RowPolicy) {
		if policy.LinkedInfoRegister != nil && policy.LinkedInfoRegister.WhenMissing != nil {
			addSources(*policy.LinkedInfoRegister.WhenMissing)
		}
		if policy.ReferenceWhere != nil {
			addSources(*policy.ReferenceWhere)
		}
		if policy.TablePart != nil && policy.TablePart.Where != nil {
			addSources(*policy.TablePart.Where)
		}
		if src := policy.Value.UserCard; src != nil {
			key, _ := src.MarshalJSON()
			sources[string(key)] = *src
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
		value, err := readUserCardSource(ctx, resolver, desc, u.ID)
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

type userCardCacheKey struct {
	user, account, field                                               string
	card                                                               *metadata.Entity
	part                                                               *metadata.TablePart
	columnPath, catalogMatch                                           string
	fallbackToReference, allowEmpty, uniqueProjectedValue, completeSet bool
	latest                                                             *metadata.InfoRegister
}

type cachedUserCardResolver struct {
	upstream UserCardResolver
	mu       sync.Mutex
	values   map[userCardCacheKey]storage.UserCardValue
}

func (r *cachedUserCardResolver) ReadUserCardSource(ctx context.Context, desc storage.UserCardDescriptor, user string) (storage.UserCardValue, error) {
	key := userCardCacheKey{
		user: user, card: desc.Catalog, account: desc.AccountField.Name, field: desc.Field.Name, part: desc.TablePart,
		columnPath: desc.ColumnPath(), catalogMatch: desc.CatalogMatchKey(), fallbackToReference: desc.FallbackToReference, allowEmpty: desc.AllowEmpty, uniqueProjectedValue: desc.UniqueProjectedValue, completeSet: desc.CompleteSet,
		latest: desc.LatestInfoRegister,
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if got, ok := r.values[key]; ok {
		return got, nil
	}
	got, err := r.upstream.ReadUserCardSource(ctx, desc, user)
	if err == nil {
		r.values[key] = got
	}
	return got, err
}
