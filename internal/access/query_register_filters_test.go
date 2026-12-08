package access

import (
	"context"
	"reflect"
	"testing"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
	"github.com/ivantit66/onebase/internal/storage"
)

func TestQueryRegisterRowFiltersKeepRoleAndMandatoryPolicies(t *testing.T) {
	fields := []metadata.Field{{Name: "Direction", Type: metadata.FieldTypeString}}
	turnover := &metadata.Register{Name: "Turnover", Dimensions: fields}
	facts := &metadata.InfoRegister{Name: "Facts", Dimensions: fields}
	balance := &metadata.AccountRegister{Name: "Balance", Resources: fields}
	rolePredicate := auth.RowPolicy{Field: "Direction", Op: "eq", Value: auth.RowValue{Literal: "own"}}
	mandatoryPredicate := auth.RowPolicy{Field: "Direction", Op: "eq", Value: auth.RowValue{Literal: "assigned"}}
	unrestricted := &auth.Role{Name: "Reader", Permissions: auth.Permission{
		Registers: map[string][]string{turnover.Name: {"read"}, balance.Name: {"read"}},
		InfoRegs:  map[string][]string{facts.Name: {"read"}},
	}}
	policies := func(p auth.RowPolicy) auth.RowAccess {
		return auth.RowAccess{
			Registers: map[string]auth.RowPolicies{turnover.Name: {"read": p}, balance.Name: {"read": p}},
			InfoRegs:  map[string]auth.RowPolicies{facts.Name: {"read": p}},
		}
	}
	restricted := &auth.Role{Name: "Scoped reader", Permissions: unrestricted.Permissions}
	restricted.Permissions.RowAccess = policies(rolePredicate)
	mandatory := &auth.MandatoryRowAccess{Rules: policies(mandatoryPredicate), ExceptRoles: []string{"Reader"}}
	registers := map[query.SourceRef]*metadata.Entity{
		{Kind: "register", Name: turnover.Name}: storage.RegisterPredicateEntity(turnover),
		{Kind: "inforeg", Name: facts.Name}:     storage.InfoRegisterPredicateEntity(facts),
		{Kind: "register", Name: balance.Name}:  storage.AccountRegisterPredicateEntity(balance),
	}
	cases := []struct {
		name      string
		roles     []*auth.Role
		mandatory *auth.MandatoryRowAccess
		want      int
	}{
		{name: "without grants"},
		{name: "without row policies", roles: []*auth.Role{unrestricted}},
		{name: "role filters", roles: []*auth.Role{restricted}, want: 3},
		{name: "unrestricted role overrides scoped grant", roles: []*auth.Role{restricted, unrestricted}},
		{name: "mandatory scope for fixed report without read grant", mandatory: mandatory, want: 3},
		{name: "mandatory scope and role filters", roles: []*auth.Role{restricted}, mandatory: mandatory, want: 3},
		{name: "mandatory exception for role", roles: []*auth.Role{unrestricted}, mandatory: mandatory},
	}
	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			user := &auth.User{ID: "test-user", Roles: tc.roles}
			dc := DecisionContext{Lookup: scopedLookup{scope: tc.mandatory}}
			got, err := QueryRowFiltersWithContext(ctx, user, nil,
				[]*metadata.Register{turnover}, []*metadata.InfoRegister{facts}, []*metadata.AccountRegister{balance}, dc)
			if err != nil || len(got) != tc.want {
				t.Fatalf("got %d filters, want %d, error %v", len(got), tc.want, err)
			}
			for source, entity := range registers {
				decision, err := QuerySourceReadDecision(ctx, user, source.Kind, source.Name, entity, dc)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got[source], decision.Predicate) {
					t.Errorf("filter for %v differs from the direct decision: got %+v, want %+v", source, got[source], decision.Predicate)
				}
			}
		})
	}
}
