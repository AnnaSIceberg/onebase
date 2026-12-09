package entityservice

import (
	"context"
	"testing"

	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
)

func TestAssignScopedRootOwner(t *testing.T) {
	ctx := auth.ContextWithUser(context.Background(), &auth.User{ID: "author"})
	entity := &metadata.Entity{ScopedCreateRootOwner: "OwnerID"}
	for _, tc := range []struct {
		name   string
		create bool
		parent any
		folder any
		want   any
	}{
		{name: "root", create: true, want: "author"},
		{name: "empty string", create: true, parent: "", want: "author"},
		{name: "inside folder", create: true, parent: "folder"},
		{name: "new folder", create: true, folder: true},
		{name: "edit", create: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := SaveRequest{Entity: entity, IsNew: tc.create, Fields: map[string]any{
				"ownerid": "submitted", "parent_id": tc.parent, "is_folder": tc.folder,
			}}
			assignScopedRootOwner(ctx, &req)
			if _, ok := req.Fields["ownerid"]; ok {
				t.Fatal("client-supplied owner remained writable")
			}
			if got := req.Fields["OwnerID"]; got != tc.want {
				t.Fatalf("owner %v, want %v", got, tc.want)
			}
		})
	}
}
