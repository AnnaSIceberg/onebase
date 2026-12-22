package auth

import "testing"

func TestCombinedDocumentGrant(t *testing.T) {
	a := &Role{Name: "A", Permissions: Permission{Documents: map[string][]string{"D": {"read", "write@b", "post@b", "create@b"}}}}
	b := &Role{Name: "B"}
	for _, roles := range [][]*Role{{a}, {b}, {a, b}, {b, a}, {a, a}} {
		u := &User{Roles: roles}
		for _, op := range []string{"create", "write", "post", "unpost", "delete"} {
			want := len(roles) == 2 && roles[0] != roles[1] && op != "unpost" && op != "delete"
			if u.Has("document", "D", op) != want || u.Has("document", "other", op) || u.Has("catalog", "D", op) {
				t.Fatal(roles, op)
			}
		}
	}
}
