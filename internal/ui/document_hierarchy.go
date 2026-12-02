package ui

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/auth"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/query"
)

const (
	documentHierarchyDepth = 8
	documentHierarchyNodes = 200
)

type hierarchyRef struct {
	entity string
	id     uuid.UUID
}

func (ref hierarchyRef) url() string {
	return "/ui/document/" + url.PathEscape(strings.ToLower(ref.entity)) + "/" + ref.id.String()
}

type hierarchyNode struct {
	ref            hierarchyRef
	date           time.Time
	row            map[string]any
	Title          string
	URL            string
	Task, Selected bool
	Children       []*hierarchyNode
}

type hierarchyLink struct {
	owner, target, tablePart string
	field                    string
}

type documentHierarchy struct {
	s           *Server
	ctx         context.Context
	lang        string
	opts        query.CompileOpts
	entities    map[string]*metadata.Entity
	outgoing    map[string][]hierarchyLink
	incoming    map[string][]hierarchyLink
	cache       map[hierarchyRef]*hierarchyNode
	numberLinks []hierarchyNumberLink
	numberCache map[hierarchyNumberKey]hierarchyRef
	shown       map[hierarchyRef]bool
	truncated   bool
}

func canOpenDocumentHierarchy(ctx context.Context, form *metadata.FormModule) bool {
	if form == nil {
		return false
	}
	action := form.Actions["hierarchy"]
	if action == nil || action.Visible != nil && !*action.Visible || len(action.Roles) == 0 && !action.IncludeAdmin {
		return false
	}
	user := auth.UserFromContext(ctx)
	if action.IncludeAdmin && user != nil && user.IsAdmin {
		return true
	}
	return len(action.Roles) != 0 && auth.RoleScopeMatches(user, action.Roles, nil, false)
}

func (s *Server) documentHierarchy(w http.ResponseWriter, r *http.Request) {
	entity := s.getEntity(w, r)
	if entity == nil {
		return
	}
	ctx := r.Context()
	if entity.Kind != metadata.KindDocument || !canOpenDocumentHierarchy(ctx, pickManagedFormCtx(ctx, entity, "object")) {
		s.renderForbidden(w, r)
		return
	}
	if !s.requirePerm(w, r, string(entity.Kind), entity.Name, "read") {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	row := s.readObjectFormRow(w, r, entity, id)
	if row == nil {
		return
	}
	if err := s.checkHierarchyFormOpen(ctx, entity, id); err != nil {
		s.renderReadHookDenied(w, r, err)
		return
	}
	opts, err := s.queryCompileOptionsWithAccess(ctx, "", nil)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	graph := documentHierarchy{
		s: s, ctx: ctx, lang: s.resolveLang(r), opts: opts,
		entities: make(map[string]*metadata.Entity),
		outgoing: make(map[string][]hierarchyLink), incoming: make(map[string][]hierarchyLink),
		cache: make(map[hierarchyRef]*hierarchyNode), numberCache: make(map[hierarchyNumberKey]hierarchyRef), shown: make(map[hierarchyRef]bool),
	}
	graph.indexLinks()
	root := graph.makeNode(entity, id, row)
	root.Selected = true
	graph.shown[root.ref] = true
	roots, err := graph.parents(root, 0)
	if err == nil {
		err = graph.children([]*hierarchyNode{root})
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, "page-document-hierarchy", map[string]any{
		"HierarchyRoots": roots, "HierarchyTruncated": graph.truncated,
	})
}

// Some object forms reject reads in their server-side initialization.
// Only forms with a read-only initializer explicitly opt in to this check.
func (s *Server) checkHierarchyFormOpen(ctx context.Context, entity *metadata.Entity, id uuid.UUID) error {
	form := pickManagedFormCtx(ctx, entity, "object")
	if form != nil {
		if action := form.Actions["hierarchy"]; action != nil && action.CheckCreate {
			return s.executeFormCreateHook(ctx, entity, form, map[string]any{"ID": id.String()}, nil, true)
		}
	}
	return nil
}

func (g *documentHierarchy) indexLinks() {
	all := g.s.reg.Entities()
	for _, entity := range all {
		if entity.Kind == metadata.KindDocument && g.s.canCtx(g.ctx, string(entity.Kind), entity.Name, "read") {
			g.entities[entity.Name] = entity
		}
	}
	for _, entity := range all {
		if g.entities[entity.Name] == nil {
			continue
		}
		masks := g.s.fieldDecisions(g.ctx, entity)
		g.indexNumberLink(entity)
		for _, field := range entity.Fields {
			if decision, _ := fieldDecisionByName(masks, field.Name); !decision.Masked() {
				g.addLink(entity.Name, "", field)
			}
		}
		for _, part := range entity.TableParts {
			for _, field := range part.Fields {
				g.addLink(entity.Name, part.Name, field)
			}
		}
	}
}

func (g *documentHierarchy) addLink(owner, tablePart string, field metadata.Field) {
	if field.RefEntity == "" {
		return
	}
	target := g.s.reg.GetEntity(field.RefEntity)
	if target == nil || g.entities[target.Name] == nil {
		return
	}
	link := hierarchyLink{owner: owner, target: target.Name, tablePart: tablePart, field: field.Name}
	g.incoming[target.Name] = append(g.incoming[target.Name], link)
	g.outgoing[owner] = append(g.outgoing[owner], link)
}

func (g *documentHierarchy) makeNode(entity *metadata.Entity, id uuid.UUID, row map[string]any) *hierarchyNode {
	ref := hierarchyRef{entity: entity.Name, id: id}
	node := &hierarchyNode{ref: ref, row: row, URL: ref.url(), Title: entity.DisplayName(g.lang)}
	masked := cloneRecord(row)
	g.s.maskRecordWithDecisions(g.s.recordFieldDecisions(g.ctx, entity, row), masked)
	if number := hierarchyString(masked, "Номер"); number != "" {
		node.Title += " " + number
	}
	node.date = hierarchyDate(masked)
	if !node.date.IsZero() {
		node.Title += " от " + node.date.In(time.Local).Format("02.01.2006 15:04:05")
	}
	if form := pickManagedFormCtx(g.ctx, entity, "object"); form != nil {
		if action := form.Actions["hierarchy"]; action != nil && action.DescriptionField != "" {
			node.Task = true
			if description := hierarchyString(masked, action.DescriptionField); description != "" {
				node.Title += " — " + description
			}
		}
	}
	g.cache[ref] = node
	return node
}

func (g *documentHierarchy) load(ref hierarchyRef) (*hierarchyNode, error) {
	if cached, ok := g.cache[ref]; ok {
		return cached, nil
	}
	if len(g.cache) >= documentHierarchyNodes*4 {
		return nil, nil
	}
	entity := g.entities[ref.entity]
	row, err := g.s.store.GetByID(g.ctx, ref.entity, ref.id, entity)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	g.cache[ref] = nil
	if row == nil || !g.s.rowAllowedContext(g.ctx, entity, "read", row) {
		return nil, nil
	}
	if err := g.s.runFormReadHook(g.ctx, entity, pickObjectFormWithReadHook(entity), ref.id); err != nil {
		return nil, nil
	}
	if err := g.s.checkHierarchyFormOpen(g.ctx, entity, ref.id); err != nil {
		return nil, nil
	}
	return g.makeNode(entity, ref.id, row), nil
}

func (g *documentHierarchy) parents(node *hierarchyNode, depth int) ([]*hierarchyNode, error) {
	entity := g.entities[node.ref.entity]
	parts := make(map[string][]map[string]any)
	found := make(map[hierarchyRef]bool)
	for _, link := range g.outgoing[node.ref.entity] {
		rows := []map[string]any{node.row}
		if link.tablePart != "" {
			var ok bool
			if rows, ok = parts[link.tablePart]; !ok {
				for _, part := range entity.TableParts {
					if part.Name != link.tablePart {
						continue
					}
					var err error
					rows, err = g.s.store.GetTablePartRows(g.ctx, entity.Name, part.Name, node.ref.id, part)
					if err != nil {
						return nil, err
					}
					parts[link.tablePart] = rows
					break
				}
			}
		}
		for _, row := range rows {
			if ref, ok := hierarchyRecordRef(row, link.field, link.target); ok && !g.shown[ref] {
				found[ref] = true
			}
		}
	}
	for _, link := range g.numberLinks {
		if link.owner != node.ref.entity {
			continue
		}
		number := hierarchyString(node.row, link.field)
		branch := hierarchyString(node.row, link.branchField)
		parent, err := g.findNumberParent(link, branch, number)
		if err != nil {
			return nil, err
		}
		if parent.id != uuid.Nil && !g.shown[parent] {
			found[parent] = true
		}
	}
	parents, err := g.visible(found)
	if err != nil {
		return nil, err
	}
	// A boundary node may be a leaf or point only to an already shown node.
	if depth == documentHierarchyDepth {
		g.truncated = g.truncated || len(parents) != 0
		return []*hierarchyNode{node}, nil
	}
	for _, parent := range parents {
		g.shown[parent.ref] = true
	}
	if len(parents) == 1 {
		parents[0].Children = append(parents[0].Children, node)
		return g.parents(parents[0], depth+1)
	}
	return append(parents, node), nil
}

func (g *documentHierarchy) children(frontier []*hierarchyNode) error {
	for depth := 0; len(frontier) != 0; depth++ {
		atBoundary := depth == documentHierarchyDepth || len(g.shown) >= documentHierarchyNodes
		if atBoundary && g.truncated {
			break
		}
		groups := make(map[string][]any)
		for _, node := range frontier {
			groups[node.ref.entity] = append(groups[node.ref.entity], node.ref.id.String())
		}
		found := make(map[hierarchyRef]map[hierarchyRef]bool)
		for entity, ids := range groups {
			for _, link := range g.incoming[entity] {
				if err := g.findChildren(found, link, ids); err != nil {
					return err
				}
			}
		}
		for _, link := range g.numberLinks {
			if len(groups[link.target]) == 0 {
				continue
			}
			if err := g.findNumberChildren(found, frontier, link); err != nil {
				return err
			}
		}
		var next []*hierarchyNode
		for _, parent := range frontier {
			nodes, err := g.visible(found[parent.ref])
			if err != nil {
				return err
			}
			if atBoundary {
				if g.truncated || len(nodes) != 0 {
					g.truncated = true
					return nil
				}
				continue
			}
			for _, child := range nodes {
				parent.Children = append(parent.Children, child)
				g.shown[child.ref] = true
				next = append(next, child)
			}
		}
		frontier = next
	}
	return nil
}

func (g *documentHierarchy) findChildren(found map[hierarchyRef]map[hierarchyRef]bool, link hierarchyLink, ids []any) error {
	source := "Документ." + link.owner
	if link.tablePart != "" {
		source += "." + link.tablePart
	}
	text := fmt.Sprintf("ВЫБРАТЬ РАЗЛИЧНЫЕ Д.Ссылка КАК Потомок, Д.%s КАК Основание "+
		"ИЗ %s КАК Д ГДЕ Д.%s В (&Основания)", link.field, source, link.field)
	opts := g.opts
	opts.Params = map[string]any{"Основания": ids}
	res, err := query.Compile(text, opts)
	if err != nil {
		return err
	}
	rows, _, _, err := query.RunLimit(g.ctx, g.s.store, &res, documentHierarchyNodes)
	if err != nil {
		return err
	}
	for _, row := range rows {
		parent, parentOK := hierarchyRecordRef(row, "Основание", link.target)
		child, childOK := hierarchyRecordRef(row, "Потомок", link.owner)
		if !parentOK || !childOK || g.shown[child] {
			continue
		}
		addHierarchyChild(found, parent, child)
	}
	return nil
}

func addHierarchyChild(found map[hierarchyRef]map[hierarchyRef]bool, parent, child hierarchyRef) {
	if found[parent] == nil {
		found[parent] = make(map[hierarchyRef]bool)
	}
	found[parent][child] = true
}

func (g *documentHierarchy) visible(refs map[hierarchyRef]bool) ([]*hierarchyNode, error) {
	var nodes []*hierarchyNode
	for ref := range refs {
		if g.shown[ref] {
			continue
		}
		node, err := g.load(ref)
		if err != nil {
			return nil, err
		}
		if node != nil {
			nodes = append(nodes, node)
		}
	}
	slices.SortFunc(nodes, func(a, b *hierarchyNode) int {
		if order := a.date.Compare(b.date); order != 0 {
			return order
		}
		if order := cmp.Compare(a.Title, b.Title); order != 0 {
			return order
		}
		return cmp.Compare(a.ref.id.String(), b.ref.id.String())
	})
	if remaining := documentHierarchyNodes - len(g.shown); len(nodes) > remaining {
		g.truncated = true
		nodes = nodes[:remaining]
	}
	return nodes, nil
}

func hierarchyRecordRef(row map[string]any, field, target string) (hierarchyRef, bool) {
	id, err := uuid.Parse(hierarchyString(row, field))
	return hierarchyRef{entity: target, id: id}, err == nil && id != uuid.Nil
}

func hierarchyString(row map[string]any, field string) string {
	value, _ := maskCIKeyValue(row, field)
	if value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}

func hierarchyDate(row map[string]any) time.Time {
	value, _ := maskCIKeyValue(row, "Дата")
	if date, ok := value.(time.Time); ok {
		return date
	}
	valueText, _ := value.(string)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05-07:00", "2006-01-02 15:04:05", "2006-01-02T15:04:05", time.DateOnly} {
		if date, err := time.ParseInLocation(layout, valueText, time.Local); err == nil {
			return date
		}
	}
	return time.Time{}
}
