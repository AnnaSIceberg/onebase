package report

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestUserCardDefaultReferenceIDs(t *testing.T) {
	moscow := uuid.New()
	petersburg := uuid.New()
	for _, tc := range []struct {
		name string
		rule UserCardDefault
		want []uuid.UUID
	}{
		{"single", UserCardDefault{Equals: moscow.String()}, []uuid.UUID{moscow}},
		{"two", UserCardDefault{EqualsAny: []string{moscow.String(), petersburg.String()}}, []uuid.UUID{moscow, petersburg}},
		{"empty", UserCardDefault{}, nil},
		{"both", UserCardDefault{Equals: moscow.String(), EqualsAny: []string{petersburg.String()}}, nil},
		{"invalid", UserCardDefault{EqualsAny: []string{moscow.String(), "not a UUID"}}, nil},
		{"zero", UserCardDefault{EqualsAny: []string{uuid.Nil.String()}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.rule.referenceIDs()
			if (err != nil) != (tc.want == nil) || !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}
