package entityservice

import (
	"context"

	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

// InteractiveCreateBlockMessage resolves the instance-level creation setting.
// A configured setting fails closed on malformed values or unreadable storage.
func InteractiveCreateBlockMessage(ctx context.Context, store *storage.DB, ent *metadata.Entity) string {
	block := ent.InteractiveCreateBlock
	if block == nil {
		return ""
	}
	value, found, err := store.GetSetting(ctx, block.Setting)
	if err != nil {
		return block.Message
	}
	if !found {
		return ""
	}
	blocked, valid := storage.ParseBoolValue(value)
	if !valid || blocked {
		return block.Message
	}
	return ""
}
