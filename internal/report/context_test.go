package report_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/report"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
)

type contextReader struct {
	value storage.UserCardValue
	calls int
	actor string
	err   error
}

func (r *contextReader) ReadUserCardSource(_ context.Context, _ storage.UserCardDescriptor, actor string) (storage.UserCardValue, error) {
	r.calls++
	r.actor = actor
	return r.value, r.err
}

func TestReportTrustedContext(t *testing.T) {
	id := uuid.NewString()
	reg := runtime.NewRegistry()
	reg.Load(runtime.LoadOptions{Entities: []*metadata.Entity{{Name: "Staff", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Account", Type: "reference:_users", RefEntity: "_users"}, {Name: "Department", Type: metadata.FieldTypeString},
	}}}})
	rep := &report.Report{Params: []report.Param{
		{Name: "Actor", Type: "string", Context: &report.ParamContext{User: "login"}},
		{Name: "ActorID", Type: "reference:_users", Context: &report.ParamContext{User: "id"}},
		{Name: "Unit", Type: "string", Context: &report.ParamContext{UserCard: &auth.UserCardSource{Catalog: "Staff", AccountField: "Account", Field: "Department"}}},
		{Name: "Input", Type: "string"},
	}}
	ctx := auth.ContextWithUser(context.Background(), &auth.User{ID: id, Login: "alice"})
	reader := &contextReader{value: storage.UserCardValue{Available: true, Value: "OWN"}}
	input := map[string]any{"Actor": "bob", "actor": "evil", "ACTORID": uuid.NewString(), "Unit": "OTHER", "Input": "keep"}
	got, err := report.ResolveContextParams(ctx, rep, input, reg, reader)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || got["Actor"] != "alice" || got["ActorID"] != id || got["Unit"] != "OWN" || got["Input"] != "keep" || reader.actor != id || reader.calls != 1 {
		t.Fatalf("incorrect trusted bindings: %#v", got)
	}
	if input["Actor"] != "bob" || input["actor"] != "evil" {
		t.Fatal("caller map mutated")
	}
	if len(rep.InputParams()) != 1 || rep.InputParams()[0].Name != "Input" {
		t.Fatal("context is editable")
	}
	for _, tc := range []struct {
		name   string
		ctx    context.Context
		reader *contextReader
	}{
		{"missing-actor", context.Background(), reader},
		{"missing-card", ctx, &contextReader{}},
		{"reader-error", ctx, &contextReader{err: errors.New("private SQL failure")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := report.ResolveContextParams(tc.ctx, rep, input, reg, tc.reader); !errors.Is(err, report.ErrContextUnavailable) {
				t.Fatalf("must fail closed, got %v", err)
			}
		})
	}
	rep.External = true
	if _, err := report.ResolveContextParams(ctx, rep, input, reg, reader); err == nil {
		t.Fatal("external report obtained infrastructure context")
	}
}

func TestReportMandatoryRowAccessContext(t *testing.T) {
	reg := runtime.NewRegistry()
	reg.Load(runtime.LoadOptions{
		Entities: []*metadata.Entity{{Name: "Staff", Kind: metadata.KindCatalog, Fields: []metadata.Field{
			{Name: "Account", Type: "reference:_users", RefEntity: "_users"},
			{Name: "Service", Type: metadata.FieldTypeBool},
		}}},
	})
	reg.SetMandatoryRowAccess(&auth.MandatoryRowAccess{
		ExceptRoles: []string{"Operator"},
		ServiceFlag: &auth.UserCardSource{Catalog: "Staff", AccountField: "Account", Field: "Service"},
	})
	rep, err := report.ParseBytes([]byte("name: Context\nparams:\n  - name: Scoped\n    type: bool\n    context: {user: mandatory_row_access}\n"))
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	for _, tt := range []struct {
		name   string
		user   *auth.User
		card   storage.UserCardValue
		scoped bool
		reads  int
	}{
		{name: "administrator", user: &auth.User{ID: id, IsAdmin: true}},
		{name: "exempt role", user: &auth.User{ID: id, Roles: []*auth.Role{{Name: "Operator"}}}},
		{name: "service", user: &auth.User{ID: id}, card: storage.UserCardValue{Available: true, Value: true}, reads: 1},
		{name: "ordinary", user: &auth.User{ID: id}, card: storage.UserCardValue{Available: true, Value: false}, scoped: true, reads: 1},
		{name: "missing or ambiguous card", user: &auth.User{ID: id}, scoped: true, reads: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := auth.ContextWithUser(context.Background(), tt.user)
			reader := &contextReader{value: tt.card}
			params, err := report.ResolveContextParams(ctx, rep, map[string]any{"sCoPeD": !tt.scoped}, reg, reader)
			if err != nil || len(params) != 1 || params["Scoped"] != tt.scoped || reader.calls != tt.reads {
				t.Fatalf("scope=%v calls=%d error=%v", params, reader.calls, err)
			}
		})
	}
	ctx := auth.ContextWithUser(context.Background(), &auth.User{ID: id})
	reader := &contextReader{err: errors.New("private SQL error")}
	if _, err := report.ResolveContextParams(ctx, rep, nil, reg, reader); !errors.Is(err, report.ErrContextUnavailable) {
		t.Fatalf("expected controlled context error, got %v", err)
	}
	rep.Params[0].Type = "string"
	if err := report.ValidateContextParams(rep, reg); err == nil {
		t.Fatal("enabled mandatory row access with a string parameter")
	}
}

func TestReportContextYAML(t *testing.T) {
	for _, source := range []string{
		`{user: login}`,
		`{user_card: Staff.Department}`,
		`{user_card: {catalog: Staff, account_field: Account, field: Department}}`,
		`{catalog_name: {catalog: Prices, name: Master}}`,
		`{catalog_name: {catalog: Prices, name: Master, allow_missing: true}}`,
	} {
		r, err := report.ParseBytes([]byte("name: Context\nparams:\n  - name: Actor\n    type: string\n    context: " + source + "\n"))
		if err != nil || r.Params[0].Context == nil {
			t.Fatalf("valid context %s: %v", source, err)
		}
	}
	for _, source := range []string{
		`null`, `{}`, `{user: null}`, `{user: login, user_card: Staff.Department}`,
		`{user: login, user: id}`, `{clinet: login}`, `{user_card: null}`,
		`{catalog_name: {catalog: Prices, allow_missing: true}}`,
		`{catalog_name: {catalog: Prices, name: Master, allow_missing: "true"}}`,
		`{catalog_name: {catalog: Prices, name: Master, allow_missing: null}}`,
		`{catalog_name: {catalog: Prices, name: Master, allow_unknown: true}}`,
	} {
		if _, err := report.ParseBytes([]byte("name: Context\nparams:\n  - name: Actor\n    type: string\n    context: " + source + "\n")); err == nil {
			t.Fatalf("invalid context accepted: %s", source)
		}
	}
}
