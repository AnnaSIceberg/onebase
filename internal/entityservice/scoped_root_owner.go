package entityservice

import (
	"context"
	"fmt"
	"strings"

	"github.com/ivantit66/onebase/internal/auth"
)

func assignScopedRootOwner(ctx context.Context, req *SaveRequest) {
	field := req.Entity.ScopedCreateRootOwner
	if field == "" {
		return
	}
	var parent, folder any
	for key, value := range req.Fields {
		switch {
		case strings.EqualFold(key, field):
			delete(req.Fields, key)
		case strings.EqualFold(key, "parent_id"):
			parent = value
		case strings.EqualFold(key, "is_folder"):
			folder = value
		}
	}
	actor := auth.UserFromContext(ctx)
	if !req.IsNew || actor == nil || actor.ID == "" ||
		(parent != nil && fmt.Sprint(parent) != "") {
		return
	}
	switch strings.ToLower(fmt.Sprint(folder)) {
	case "true", "1":
		return
	}
	if req.Fields == nil {
		req.Fields = make(map[string]any)
	}
	req.Fields[field] = actor.ID
}
