package ui

import (
	"testing"

	"github.com/google/uuid"

	"github.com/ivantit66/onebase/internal/entityservice"
	"github.com/ivantit66/onebase/internal/metadata"
)

func TestImageUploadCommittedVersion(t *testing.T) {
	doc := &metadata.Entity{Name: "PhotoOwner", Kind: metadata.KindDocument}
	other := &metadata.Entity{Name: "Other", Kind: metadata.KindDocument}
	id := uuid.New()
	for _, tc := range []struct {
		name      string
		entity    *metadata.Entity
		id        uuid.UUID
		submitted int64
		version   int64
		want      int64
	}{
		{"own upload", doc, id, 7, 8, 8},
		{"intervening edit", doc, id, 7, 9, 0},
		{"other record", doc, uuid.New(), 7, 8, 0},
		{"other document", other, id, 7, 8, 0},
		{"no version", doc, id, 0, 1, 0},
		{"old version", doc, id, 7, 7, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got int64
			observe := observeImageSave(doc, id, tc.submitted, &got)
			observe(tc.entity, entityservice.SaveResult{ID: tc.id, Version: tc.version})
			if got != tc.want {
				t.Fatalf("got version %d, want %d", got, tc.want)
			}
		})
	}
}
