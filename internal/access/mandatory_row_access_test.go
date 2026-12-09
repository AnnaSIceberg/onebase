package access

import (
	"context"
	"testing"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

type scopedLookup struct {
	entities map[string]*metadata.Entity
	scope    *auth.MandatoryRowAccess
}

func (l scopedLookup) GetEntity(name string) *metadata.Entity       { return l.entities[name] }
func (l scopedLookup) MandatoryRowAccess() *auth.MandatoryRowAccess { return l.scope }

type cardValueResolver struct {
	service    bool
	directions []any
}

func TestMandatoryCatalogReadException(t *testing.T) {
	item := &metadata.Entity{Name: "Item", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Direction", Type: metadata.FieldTypeString},
	}}
	warehouse := &metadata.Entity{Name: "Warehouse", Kind: metadata.KindCatalog, Fields: item.Fields}
	doc := &metadata.Entity{Name: "Shipment", Kind: metadata.KindDocument, Fields: item.Fields}
	policy := auth.RowPolicy{Field: "Direction", Op: "eq", Value: auth.RowValue{Literal: "assigned"}}
	lookup := scopedLookup{
		entities: map[string]*metadata.Entity{item.Name: item, warehouse.Name: warehouse, doc.Name: doc},
		scope: &auth.MandatoryRowAccess{
			CatalogReadExceptRoles: map[string][]string{item.Name: {"Keeper", "WarehouseLead"}},
			Rules: auth.RowAccess{
				Catalogs: map[string]auth.RowPolicies{
					item.Name:      {"read": policy, "write": policy},
					warehouse.Name: {"read": policy},
				},
				Documents: map[string]auth.RowPolicies{doc.Name: {"read": policy}},
			},
		},
	}
	grants := auth.Permission{
		Catalogs:  map[string][]string{item.Name: {"read", "write"}, warehouse.Name: {"read"}},
		Documents: map[string][]string{doc.Name: {"read"}},
	}
	keeper := &auth.Role{Name: "keeper", Permissions: grants}
	lead := &auth.Role{Name: "WarehouseLead", Permissions: grants}
	ordinary := &auth.Role{Name: "Ordinary", Permissions: grants}
	withoutRead := &auth.Role{Name: keeper.Name}
	roleRestricted := *keeper
	roleRestricted.Permissions.RowAccess = auth.RowAccess{Catalogs: map[string]auth.RowPolicies{
		item.Name: {"read": {Field: "Direction", Op: "eq", Value: auth.RowValue{Literal: "role restriction"}}},
	}}
	ctx := context.Background()
	dc := DecisionContext{Lookup: lookup}
	for _, tc := range []struct {
		name         string
		roles        []*auth.Role
		entity       *metadata.Entity
		op           string
		allowed      bool
		unrestricted bool
		mandatory    bool
	}{
		{"keeper reads catalog", []*auth.Role{keeper}, item, "read", true, true, false},
		{"lead reads catalog", []*auth.Role{lead}, item, "read", true, true, false},
		{"keeper combined with another role", []*auth.Role{keeper, ordinary}, item, "read", true, true, false},
		{"ordinary role still scoped", []*auth.Role{ordinary}, item, "read", true, false, true},
		{"read exception cannot grant access", []*auth.Role{withoutRead}, item, "read", false, false, true},
		{"grant must come from an exempt role", []*auth.Role{withoutRead, ordinary}, item, "read", true, false, true},
		{"role restriction remains", []*auth.Role{&roleRestricted}, item, "read", true, false, false},
		{"keeper write remains scoped", []*auth.Role{keeper}, item, "write", true, false, true},
		{"warehouse remains scoped", []*auth.Role{keeper}, warehouse, "read", true, false, true},
		{"document remains scoped", []*auth.Role{keeper}, doc, "read", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &auth.User{ID: "staff", Roles: tc.roles}
			kind := string(tc.entity.Kind)
			got, err := DecideWithContext(ctx, u, kind, tc.entity.Name, tc.op, tc.entity, dc)
			if err != nil || got.Allowed != tc.allowed || got.Unrestricted != tc.unrestricted {
				t.Fatalf("got %+v, %v", got, err)
			}
			if mandatory := HasMandatoryRowPolicy(u, lookup, kind, tc.entity.Name, tc.op); mandatory != tc.mandatory {
				t.Fatalf("mandatory policy present = %t, want %t", mandatory, tc.mandatory)
			}
		})
	}
}

func (r cardValueResolver) ReadUserCardSource(_ context.Context, desc storage.UserCardDescriptor, _ string) (storage.UserCardValue, error) {
	if desc.TablePart != nil {
		return storage.UserCardValue{Available: len(r.directions) > 0, Values: r.directions}, nil
	}
	return storage.UserCardValue{Available: true, Value: r.service}, nil
}

func TestMandatoryRowAccessSurvivesUnrestrictedRole(t *testing.T) {
	doc := &metadata.Entity{Name: "Job", Kind: metadata.KindDocument, Fields: []metadata.Field{
		{Name: "Direction", Type: metadata.FieldTypeString},
	}}
	card := &metadata.Entity{Name: "Staff", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Account", Type: metadata.FieldTypeString, RefEntity: "_users"},
		{Name: "Service", Type: metadata.FieldTypeBool},
	}, TableParts: []metadata.TablePart{{Name: "Directions", Fields: []metadata.Field{{Name: "Direction", Type: metadata.FieldTypeString}}}}}
	scope := &auth.MandatoryRowAccess{
		ExceptRoles: []string{"Operator"},
		ServiceFlag: &auth.UserCardSource{Catalog: card.Name, AccountField: "Account", Field: "Service"},
		Rules: auth.RowAccess{Documents: map[string]auth.RowPolicies{
			doc.Name: {"read": {Field: "Direction", Op: "in", Value: auth.RowValue{UserCard: &auth.UserCardSource{
				Catalog: card.Name, AccountField: "Account", TablePart: "Directions", Column: "Direction",
			}}}},
		}},
	}
	lookup := scopedLookup{entities: map[string]*metadata.Entity{doc.Name: doc, card.Name: card}, scope: scope}
	fullGrant := &auth.Role{Name: "Additional", Permissions: auth.Permission{Documents: map[string][]string{doc.Name: {"read"}}}}
	ordinary := &auth.Role{Name: "Warehouse"}
	operator := &auth.Role{Name: "Operator"}
	u := &auth.User{ID: "synthetic", Roles: []*auth.Role{ordinary, fullGrant}}
	decide := func(u *auth.User, resolver UserCardResolver) Decision {
		decision, err := DecideWithContext(context.Background(), u, "document", doc.Name, "read", doc, DecisionContext{Lookup: lookup, Resolver: resolver})
		if err != nil {
			t.Fatal(err)
		}
		return decision
	}
	decision := decide(u, cardValueResolver{directions: []any{"LPC-own"}})
	if !decision.Allowed || decision.Unrestricted || decision.Predicate == nil || decision.Predicate.Op != "in" {
		t.Fatalf("unconditional role widened the project rule: %+v", decision)
	}
	empty := decide(u, cardValueResolver{})
	if empty.Unrestricted || empty.Predicate == nil {
		t.Fatalf("empty directions made the scope unrestricted: %+v", empty)
	}
	if svc := decide(u, cardValueResolver{service: true}); !svc.Allowed || !svc.Unrestricted {
		t.Fatalf("service exemption: %+v", svc)
	}
	u.Roles = append(u.Roles, operator)
	if special := decide(u, nil); !special.Allowed || !special.Unrestricted {
		t.Fatalf("operator exemption: %+v", special)
	}
	if denied := decide(&auth.User{ID: "synthetic", Roles: []*auth.Role{operator}}, nil); denied.Allowed {
		t.Fatal("scope exemption granted an object permission")
	}
	fixedReportUser := &auth.User{ID: "synthetic", Roles: []*auth.Role{ordinary}}
	resolver := cardValueResolver{directions: []any{"LPC-own"}}
	if direct := decide(fixedReportUser, resolver); direct.Allowed {
		t.Fatal("the project policy granted direct read")
	}
	predicates, err := QueryRowFiltersWithContext(context.Background(), fixedReportUser,
		[]*metadata.Entity{doc}, nil, nil, nil, DecisionContext{Lookup: lookup, Resolver: resolver})
	if err != nil || len(predicates) != 1 {
		t.Fatalf("missing scoped predicate for an explicitly allowed fixed report source: %v", err)
	}

	inactive := false
	scope.Enabled = &inactive
	if disabled := decide(u, nil); !disabled.Allowed || !disabled.Unrestricted {
		t.Fatalf("disabled project rule affected the ordinary grant: %+v", disabled)
	}
	if HasMandatoryRowPolicy(u, lookup, "document", doc.Name, "read") {
		t.Fatal("disabled project rule still marks the document as scoped")
	}

}

func TestMandatoryReadExceptionKeepsOrdinaryPermissions(t *testing.T) {
	job := &metadata.Entity{Name: "Job", Kind: metadata.KindDocument, Fields: []metadata.Field{
		{Name: "Direction", Type: metadata.FieldTypeString},
	}}
	policy := auth.RowPolicy{Field: "Direction", Op: "eq", Value: auth.RowValue{Literal: "assigned"}}
	lookup := scopedLookup{
		entities: map[string]*metadata.Entity{job.Name: job},
		scope: &auth.MandatoryRowAccess{Rules: auth.RowAccess{Documents: map[string]auth.RowPolicies{
			job.Name: {"read": policy, "write": policy},
		}}},
	}
	dc := DecisionContext{Lookup: lookup}
	finance := &auth.Role{Name: "Finance", Permissions: auth.Permission{Documents: map[string][]string{
		job.Name: {"read", "write"},
	}}}
	cashier := &auth.Role{Name: "Cashier", Permissions: finance.Permissions}
	financeUser := &auth.User{ID: "finance", Roles: []*auth.Role{finance}}
	cashierUser := &auth.User{ID: "cashier", Roles: []*auth.Role{cashier}}
	withoutRead := &auth.User{ID: "no-read", Roles: []*auth.Role{{Name: finance.Name}}}
	roleRestricted := *finance
	roleRestricted.Permissions.RowAccess = auth.RowAccess{Documents: map[string]auth.RowPolicies{
		job.Name: {"read": {Field: "Direction", Op: "eq", Value: auth.RowValue{Literal: "explicit"}}},
	}}
	restrictedUser := &auth.User{ID: "restricted", Roles: []*auth.Role{&roleRestricted}}
	ctx := context.Background()
	scoped := func(u *auth.User) context.Context {
		return WithMandatoryReadException(auth.ContextWithUser(ctx, u), []string{finance.Name})
	}
	for _, tc := range []struct {
		name         string
		ctx          context.Context
		user         *auth.User
		op           string
		allowed      bool
		unrestricted bool
	}{
		{"ordinary finance read", ctx, financeUser, "read", true, false},
		{"scoped finance read", scoped(financeUser), financeUser, "read", true, true},
		{"another entry point clears scope", WithMandatoryReadException(scoped(financeUser), nil), financeUser, "read", true, false},
		{"scoped finance write", scoped(financeUser), financeUser, "write", true, false},
		{"cashier still scoped", scoped(cashierUser), cashierUser, "read", true, false},
		{"context cannot widen another actor", scoped(financeUser), restrictedUser, "read", true, false},
		{"explicit role restriction retained", scoped(restrictedUser), restrictedUser, "read", true, false},
		{"ordinary read grant still required", scoped(withoutRead), withoutRead, "read", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecideWithContext(tc.ctx, tc.user, "document", job.Name, tc.op, job, dc)
			if err != nil || got.Allowed != tc.allowed || got.Unrestricted != tc.unrestricted {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
	filters, err := QueryRowFiltersWithContext(scoped(withoutRead), withoutRead, []*metadata.Entity{job}, nil, nil, nil, dc)
	if err != nil || len(filters) != 1 {
		t.Fatalf("report source without ordinary read permission lost its filter: %v, %v", filters, err)
	}
}

func TestMandatoryReportEnforcementDoesNotChangeOrdinaryAccess(t *testing.T) {
	doc := &metadata.Entity{Name: "Invoice", Kind: metadata.KindDocument, Fields: []metadata.Field{
		{Name: "Direction", Type: metadata.FieldTypeString},
	}}
	scope := &auth.MandatoryRowAccess{
		ExceptRoles: []string{"Finance"},
		Rules: auth.RowAccess{Documents: map[string]auth.RowPolicies{
			doc.Name: {"read": {Field: "Direction", Op: "eq", Value: auth.RowValue{Literal: "assigned"}}},
		}},
	}
	dc := DecisionContext{Lookup: scopedLookup{
		entities: map[string]*metadata.Entity{doc.Name: doc},
		scope:    scope,
	}}
	finance := &auth.Role{Name: "Finance", Permissions: auth.Permission{Documents: map[string][]string{
		doc.Name: {"read", "write"},
	}}}
	actor := &auth.User{ID: "ledger", Roles: []*auth.Role{finance}}
	ctx := auth.ContextWithUser(context.Background(), actor)
	report := WithMandatoryReadEnforcement(ctx, []string{"Finance"})
	report = WithMandatoryReadException(report, []string{"Finance"})
	for _, tc := range []struct {
		name         string
		ctx          context.Context
		op           string
		unrestricted bool
	}{
		{"ordinary reads already use the configured exemption", ctx, "read", true},
		{"report reads require the project predicate", report, "read", false},
		{"report context can be cleared", WithMandatoryReadEnforcement(report, nil), "read", true},
		{"writes keep ordinary access", report, "write", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecideWithContext(tc.ctx, actor, "document", doc.Name, tc.op, doc, dc)
			if err != nil || !got.Allowed || got.Unrestricted != tc.unrestricted {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
	filters, err := QueryRowFiltersWithContext(report, actor, []*metadata.Entity{doc}, nil, nil, nil, dc)
	if err != nil || len(filters) != 1 {
		t.Fatalf("report query lost its mandatory predicate: %v, %v", filters, err)
	}
	scope.Enabled = new(bool)
	if got, err := DecideWithContext(report, actor, "document", doc.Name, "read", doc, dc); err != nil || !got.Unrestricted {
		t.Fatalf("project switch did not disable row filtering: %+v, %v", got, err)
	}
}

func TestProjectedUserCardReferenceFallback(t *testing.T) {
	branch := &metadata.Entity{Name: "Branch", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Classifier", RefEntity: "Branch", Type: metadata.FieldType("reference:Branch")},
		{Name: "Name", Type: metadata.FieldTypeString},
	}}
	direction := &metadata.Entity{Name: "Direction", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Branch", RefEntity: "Branch", Type: metadata.FieldType("reference:Branch")},
	}}
	staff := &metadata.Entity{Name: "Staff", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Account", RefEntity: "_users", Type: metadata.FieldType("reference:_users")},
	}, TableParts: []metadata.TablePart{{Name: "Directions", Fields: []metadata.Field{
		{Name: "Direction", RefEntity: "Direction", Type: metadata.FieldType("reference:Direction")},
	}}}}
	lookup := scopedLookup{entities: map[string]*metadata.Entity{
		staff.Name: staff, direction.Name: direction, branch.Name: branch,
	}}
	src := &auth.UserCardSource{
		Catalog: staff.Name, AccountField: "Account", TablePart: "Directions",
		Column: "direction.branch.classifier", FallbackToReference: true,
	}
	descriptor, err := selectUserCardDescriptor(src, lookup)
	if err != nil {
		t.Fatal(err)
	}
	if descriptor.ColumnPath() != "Direction.Branch.Classifier" || !descriptor.FallbackToReference ||
		descriptor.Through.Next.Catalog != branch {
		t.Fatalf("unexpected classifier projection: %+v", descriptor)
	}

	src.Column = "Direction.Branch.Name"
	if _, err := selectUserCardDescriptor(src, lookup); err == nil {
		t.Fatal("reference fallback must reject a scalar projected field")
	}
}

func TestMandatoryRowAccessResolvesNestedReferenceTarget(t *testing.T) {
	region := &metadata.Entity{Name: "Region", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Key", Type: metadata.FieldTypeString},
	}}
	address := &metadata.Entity{Name: "Address", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Region", Type: "reference:Region", RefEntity: "Region"},
	}}
	line := &metadata.Entity{Name: "Line", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Address", Type: "reference:Address", RefEntity: "Address"},
	}}
	doc := &metadata.Entity{Name: "NestedJob", Kind: metadata.KindDocument, Fields: []metadata.Field{
		{Name: "Line", Type: "reference:Line", RefEntity: "Line"},
	}}
	card := &metadata.Entity{Name: "Staff", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Account", Type: metadata.FieldTypeString, RefEntity: "_users"},
	}, TableParts: []metadata.TablePart{{Name: "Directions", Fields: []metadata.Field{{Name: "Direction", Type: metadata.FieldTypeString}}}}}
	policies := auth.RowPolicies{"read": {
		Field: "Line.Address.Region.Key", Op: "in", Value: auth.RowValue{UserCard: &auth.UserCardSource{
			Catalog: card.Name, AccountField: "Account", TablePart: "Directions", Column: "Direction",
		}},
	}}
	scope := &auth.MandatoryRowAccess{Rules: auth.RowAccess{Documents: map[string]auth.RowPolicies{doc.Name: policies}}}
	lookup := scopedLookup{entities: map[string]*metadata.Entity{
		doc.Name: doc, line.Name: line, address.Name: address, region.Name: region, card.Name: card,
	}, scope: scope}
	role := &auth.Role{Name: "Reader", Permissions: auth.Permission{Documents: map[string][]string{doc.Name: {"read"}}}}
	user := &auth.User{ID: "synthetic", Roles: []*auth.Role{role}}
	dc := DecisionContext{Lookup: lookup, Resolver: cardValueResolver{directions: []any{"mine"}}}
	decision, err := DecideWithContext(t.Context(), user, "document", doc.Name, "read", doc, dc)
	if err != nil || !decision.Allowed || decision.Unrestricted {
		t.Fatalf("nested decision = %+v, %v", decision, err)
	}
	pred := decision.Predicate
	for _, ref := range []string{"Line", "Address", "Region"} {
		if pred == nil || pred.Field != ref {
			t.Fatalf("expected reference %s in %+v", ref, pred)
		}
		pred = pred.RefPredicate
	}
	if pred == nil || pred.Field != "Key" || pred.Op != "in" || len(pred.Values) != 1 || pred.Values[0] != "mine" {
		t.Fatalf("unexpected leaf %v", pred)
	}
}

func TestMandatoryTextReferenceResolvesUserCardDestination(t *testing.T) {
	job := &metadata.Entity{Name: "Job", Kind: metadata.KindDocument, Fields: []metadata.Field{
		{Name: "Direction", Type: metadata.FieldTypeString},
	}}
	memo := &metadata.Entity{Name: "Memo", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "JobKey", Type: metadata.FieldTypeString},
		{Name: "NumberKey", Type: metadata.FieldTypeNumber},
	}}
	card := &metadata.Entity{Name: "Staff", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Account", Type: "reference:_users", RefEntity: "_users"},
	}, TableParts: []metadata.TablePart{{Name: "Directions", Fields: []metadata.Field{{Name: "Direction", Type: metadata.FieldTypeString}}}}}
	read := auth.RowPolicy{Field: "JobKey.Direction", TextReference: job.Name, Op: "in", Value: auth.RowValue{
		UserCard: &auth.UserCardSource{Catalog: card.Name, AccountField: "Account", TablePart: "Directions", Column: "Direction"},
	}}
	scope := &auth.MandatoryRowAccess{Rules: auth.RowAccess{Catalogs: map[string]auth.RowPolicies{memo.Name: {"read": read}}}}
	lookup := scopedLookup{entities: map[string]*metadata.Entity{job.Name: job, memo.Name: memo, card.Name: card}, scope: scope}
	role := &auth.Role{Name: "Reader", Permissions: auth.Permission{Catalogs: map[string][]string{memo.Name: {"read"}}}}
	user := &auth.User{ID: "synthetic", Roles: []*auth.Role{role}}
	dc := DecisionContext{Lookup: lookup, Resolver: cardValueResolver{directions: []any{"mine"}}}
	decision, err := DecideWithContext(t.Context(), user, "catalog", memo.Name, "read", memo, dc)
	if err != nil || !decision.Allowed || decision.Unrestricted || decision.Predicate == nil {
		t.Fatalf("unexpected decision: %+v, %v", decision, err)
	}
	p := decision.Predicate
	if !p.TextReference || p.RefEntity != job || p.Field != "JobKey" || p.RefPredicate == nil ||
		p.RefPredicate.Field != "Direction" || len(p.RefPredicate.Values) != 1 || p.RefPredicate.Values[0] != "mine" {
		t.Fatalf("unexpected predicate: %+v", p)
	}
	read.TextReference = "Документ." + job.Name
	scope.Rules.Catalogs[memo.Name]["read"] = read
	decision, err = DecideWithContext(t.Context(), user, "catalog", memo.Name, "read", memo, dc)
	if err != nil || decision.Predicate == nil || decision.Predicate.TextReferenceKind != metadata.KindDocument || decision.Predicate.RefEntity != job {
		t.Fatalf("unexpected typed document decision: %+v, %v", decision, err)
	}
	for _, invalid := range []auth.RowPolicy{
		{Field: "JobKey.JobKey", TextReference: "Документ." + memo.Name, Value: auth.RowValue{Literal: "mine"}},
		{Field: "NumberKey.Direction", TextReference: job.Name, Value: auth.RowValue{Literal: "mine"}},
		{Field: "JobKey.Direction", TextReference: "Missing", Value: auth.RowValue{Literal: "mine"}},
		{Field: "JobKey", TextReference: job.Name, Value: auth.RowValue{Literal: "mine"}},
		{Field: "JobKey.Direction", Value: auth.RowValue{Literal: "mine"}},
	} {
		if err := ValidatePolicyWithLookup(invalid, memo, lookup); err == nil {
			t.Errorf("accepted invalid predicate: %+v", invalid)
		}
	}
}

type loginFixture struct {
	enabled bool
	roles   []*auth.Role
}

func (f loginFixture) GetConstant(context.Context, string) (any, error) {
	return f.enabled, nil
}

func (f loginFixture) GetRolesForUser(context.Context, string) ([]*auth.Role, error) {
	return f.roles, nil
}

func TestMandatoryLoginIsIndependentOfRowSwitch(t *testing.T) {
	card := &metadata.Entity{Name: "Staff", Kind: metadata.KindCatalog, Fields: []metadata.Field{
		{Name: "Account", Type: metadata.FieldTypeString, RefEntity: "_users"},
		{Name: "Service", Type: metadata.FieldTypeBool},
	}, TableParts: []metadata.TablePart{{Name: "Directions", Fields: []metadata.Field{
		{Name: "Direction", Type: metadata.FieldTypeString},
	}}}}
	const denied = "directions required"
	ctx := context.Background()
	for _, rowEnabled := range []bool{false, true} {
		scope := &auth.MandatoryRowAccess{
			Enabled:     &rowEnabled,
			ExceptRoles: []string{"Operator"},
			ServiceFlag: &auth.UserCardSource{Catalog: card.Name, AccountField: "Account", Field: "Service"},
			Login: &auth.CardLoginRule{
				EnabledConstant: "EnforceLogin",
				Required: auth.UserCardSource{Catalog: card.Name, AccountField: "Account",
					TablePart: "Directions", Column: "Direction"},
				Message: denied,
			},
		}
		lookup := scopedLookup{entities: map[string]*metadata.Entity{card.Name: card}, scope: scope}
		for _, tc := range []struct {
			name  string
			login loginFixture
			card  cardValueResolver
			admin bool
			want  string
		}{
			{name: "login disabled"},
			{name: "missing directions", login: loginFixture{enabled: true}, want: denied},
			{name: "warehouse assigned", login: loginFixture{enabled: true}, card: cardValueResolver{directions: []any{"own"}}},
			{name: "service", login: loginFixture{enabled: true}, card: cardValueResolver{service: true}},
			{name: "exempt role loaded on login", login: loginFixture{enabled: true, roles: []*auth.Role{{Name: "operator"}}}},
			{name: "admin", login: loginFixture{enabled: true}, admin: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				u := &auth.User{ID: "test", IsAdmin: tc.admin}
				got, err := CheckMandatoryLogin(ctx, u, DecisionContext{Lookup: lookup, Resolver: tc.card}, tc.login, tc.login)
				if err != nil || got != tc.want {
					t.Fatalf("row filter %v: login message %q, want %q (err %v)", rowEnabled, got, tc.want, err)
				}
			})
		}
	}
}
