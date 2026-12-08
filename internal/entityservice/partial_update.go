package entityservice

import (
	"maps"
	"strings"

	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/runtime"
)

// partialUpdateHeader supplies the complete business header to OnWrite without
// importing storage-only id/version/deletion/posted keys into the write map.
// SQLite stores booleans as integers; a loaded boolean must mean the same thing
// as the JSON boolean a form would submit. Explicit incoming values are overlaid
// afterwards and deliberately are not defaulted or coalesced here.
func partialUpdateHeader(entity *metadata.Entity, stored map[string]any) map[string]any {
	fields := make(map[string]any, len(entity.Fields)+2)
	for _, field := range entity.Fields {
		value := stored[field.Name]
		if field.Type == metadata.FieldTypeBool && value != nil {
			value = postedFlag(value)
		}
		fields[field.Name] = value
	}
	if entity.Hierarchical {
		fields["parent_id"] = stored["parent_id"]
		fields["is_folder"] = stored["is_folder"]
	}
	return fields
}

// inheritedWriteValues remembers legacy values that the partial request omitted
// and that normalization would otherwise change after merging the hook header.
func inheritedWriteValues(entity *metadata.Entity, stored, patch map[string]any) map[string]string {
	var inherited map[string]string
	for _, field := range entity.Fields {
		if !field.CleanInvisible {
			continue
		}
		text, ok := stored[field.Name].(string)
		if !ok || field.CleanWriteValue(text) == text {
			continue
		}
		present := false
		for key := range patch {
			if strings.EqualFold(key, field.Name) {
				present = true
				break
			}
		}
		if !present {
			if inherited == nil {
				inherited = make(map[string]string)
			}
			inherited[field.Name] = text
		}
	}
	return inherited
}

// cleanSaveValues keeps the full header readable by the object hooks. The
// write map leaves out untouched legacy values read for those hooks.
func cleanSaveValues(entity *metadata.Entity, obj *runtime.Object, inherited map[string]string) map[string]any {
	fields := obj.Fields
	if len(inherited) != 0 {
		fields = maps.Clone(fields)
		for name, original := range inherited {
			for key, value := range fields {
				if text, ok := value.(string); ok && text == original && strings.EqualFold(key, name) {
					delete(fields, key)
				}
			}
		}
	}
	entity.CleanObjectWriteValues(fields, obj.TablePartRows)
	if len(inherited) != 0 {
		maps.Copy(obj.Fields, fields)
	}
	return fields
}
