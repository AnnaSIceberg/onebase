package ui

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/storage"
)

// Linked images follow the saved record's read policy and read hook. The
// client previews uploads locally until the record references the new blob.
func (s *Server) linkedImageReadable(ctx context.Context, entity *metadata.Entity, id uuid.UUID) bool {
	dec, err := s.rowDecision(ctx, entity, "read")
	if err != nil || !dec.Allowed {
		return false
	}
	form := pickObjectFormWithReadHook(entity)
	for _, field := range entity.Fields {
		if !metadata.IsImage(field.Type) {
			continue
		}
		filter := storage.Predicate{Field: field.Name, Op: "eq", Value: id.String()}
		if dec.Predicate != nil {
			filter = storage.Predicate{All: []storage.Predicate{filter, *dec.Predicate}}
		}
		const pageSize = 32
		for offset := 0; ; offset += pageSize {
			rows, err := s.store.List(ctx, entity.Name, entity, storage.ListParams{
				Limit: pageSize, Offset: offset, RowFilter: &filter, RowFilterEvaluated: true,
			})
			if err != nil {
				break
			}
			for _, row := range rows {
				s.maskRecordWithDecisions(s.recordFieldDecisions(ctx, entity, row), row)
				imageID, err := uuid.Parse(asString(row[field.Name]))
				if err != nil || imageID != id {
					continue
				}
				if form == nil {
					return true
				}
				rowID, err := uuid.Parse(fmt.Sprint(row["id"]))
				if err == nil && s.runFormReadHook(ctx, entity, form, rowID) == nil {
					return true
				}
			}
			if len(rows) < pageSize {
				break
			}
		}
	}
	return false
}

func legacyRecordImageURL(entity *metadata.Entity, field string, id any, values map[string]string) string {
	if entity == nil || entity.RecordImages == nil || entity.RecordImages.Legacy == nil {
		return ""
	}
	legacy := entity.RecordImages.Legacy
	if legacy.ImageField != field || values[field] != "" || !legacyImageFilename(values[legacy.PathField]) ||
		!filepath.IsAbs(os.Getenv(legacy.DirectoryEnv)) {
		return ""
	}
	if parsed, err := uuid.Parse(asString(id)); err == nil && parsed != uuid.Nil {
		return "/ui/" + string(entity.Kind) + "/" + url.PathEscape(entity.Name) + "/" + parsed.String() + "/_legacy_image"
	}
	return ""
}

// The 1C form stores a file name, not a local or network path.
func legacyImageFilename(name string) bool {
	name = strings.TrimSpace(name)
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\:\x00")
}

func (s *Server) legacyRecordImage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	entity := s.getEntity(w, r)
	if entity == nil {
		return
	}
	if entity.RecordImages == nil || entity.RecordImages.Legacy == nil {
		http.NotFound(w, r)
		return
	}
	if !s.requirePerm(w, r, string(entity.Kind), entity.Name, "read") {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	row := s.readObjectFormRow(w, r, entity, id)
	if row == nil {
		return
	}
	legacy := entity.RecordImages.Legacy
	fields := s.recordFieldDecisions(r.Context(), entity, row)
	if fields[legacy.ImageField].Masked() || fields[legacy.PathField].Masked() {
		http.Error(w, s.tr(s.resolveLang(r), "Нет доступа"), http.StatusForbidden)
		return
	}
	filename := strings.TrimSpace(asString(row[legacy.PathField]))
	dir := os.Getenv(legacy.DirectoryEnv)
	if asString(row[legacy.ImageField]) != "" || !legacyImageFilename(filename) || !filepath.IsAbs(dir) {
		http.NotFound(w, r)
		return
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	if stat, err := root.Lstat(filename); err != nil || !stat.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	f, err := root.Open(filename)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer closeRead("архивное изображение", f)
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > 32<<20 {
		http.NotFound(w, r)
		return
	}
	var head [512]byte
	n, _ := f.ReadAt(head[:], 0)
	mime, ok := allowedImageMime(head[:n])
	if !ok {
		http.NotFound(w, r)
		return
	}
	setFileSecurityHeaders(w.Header())
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Disposition", "inline")
	http.ServeContent(w, r, "", stat.ModTime(), io.NewSectionReader(f, 0, stat.Size()))
}
