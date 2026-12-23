package ui

import (
	"context"
	"testing"

	"github.com/ivantit66/onebase/internal/access"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
)

func TestListHiddenRoles(t *testing.T) {
	doc := &metadata.Entity{Name: "Sale", Kind: metadata.KindDocument, Fields: []metadata.Field{
		{Name: "Address", Type: "string", ListHiddenRoles: []string{"Cashier"}},
		{Name: "Total", Type: "number"},
		{Name: "Note", Type: "string", ListHiddenRoles: []string{"Cashier"}},
	}}
	cashier := &auth.User{Roles: []*auth.Role{{Name: "cashier"}}}
	ctx := auth.ContextWithUser(context.Background(), cashier)
	view := listFieldView(ctx, doc)
	if len(view.Fields) != 1 || view.Fields[0].Name != "Total" {
		t.Fatal("wrong list projection")
	}
	private := access.ListPrivateFields(cashier, doc)
	if !private["address"] || !private["note"] || private["total"] {
		t.Fatal(private)
	}
	saved := &ListUserSettings{Columns: []ListColumnSetting{{Field: "Address", Visible: true}, {Field: "Note", Visible: true}}}
	cols := mergeListSettingsColumns(resolveListColumns(view), nil, saved, nil)
	if len(cols) != 1 || cols[0].Field.Name != "Total" {
		t.Fatal("old columns restored")
	}
	if len(doc.Fields) != 3 || listFieldView(context.Background(), doc) != doc {
		t.Fatal("changed original")
	}
	manager := &auth.User{Roles: []*auth.Role{{Name: "Manager"}}}
	if listFieldView(auth.ContextWithUser(context.Background(), manager), doc) != doc || len(access.ListPrivateFields(manager, doc)) != 0 {
		t.Fatal("changed manager view")
	}
}
