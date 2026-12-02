package ui

const tplDocumentHierarchy = `
{{define "document-hierarchy-command"}}
{{with .DocumentHierarchyURL}}<a class="btn btn-sm btn-secondary" href="{{.}}" target="_blank" rel="noopener" data-document-hierarchy><span aria-hidden="true">☷</span> Иерархия</a>{{end}}
{{end}}

{{define "document-hierarchy-row"}}
<button type="button" class="ob-hierarchy-node" data-document-url="{{.URL}}" title="{{.Title}}"{{if .Selected}} aria-current="true"{{end}}>
  <span class="ob-hierarchy-icon" aria-hidden="true">{{if .Task}}▣{{else}}▤{{end}}</span>{{.Title}}
</button>
{{end}}

{{define "document-hierarchy-nodes"}}
<ul class="ob-hierarchy-tree">
  {{range .}}
  <li>
    {{if .Children}}
    <details open>
      <summary>{{template "document-hierarchy-row" .}}</summary>
      {{template "document-hierarchy-nodes" .Children}}
    </details>
    {{else}}{{template "document-hierarchy-row" .}}{{end}}
  </li>
  {{end}}
</ul>
{{end}}

{{define "page-document-hierarchy"}}
{{template "head" .}}
<main class="ob-hierarchy-window">
  <h1>Иерархия</h1>
  {{if .HierarchyTruncated}}<p class="ob-hierarchy-status">Показана часть связей. Ограничение · 8 уровней и 200 записей.</p>{{end}}
  {{template "document-hierarchy-nodes" .HierarchyRoots}}
</main>
<style>
.ob-hierarchy-window { max-width: 860px; padding: 18px 22px; background: var(--ob-form-surface, #fff); }
.ob-hierarchy-window h1 { font-size: 19px; margin: 0 0 13px; }
.ob-hierarchy-status { color: #764008; margin: 0 0 10px; }
.ob-hierarchy-tree { padding-left: 18px; margin: 0; list-style: none; }
.ob-hierarchy-window > .ob-hierarchy-tree { padding-left: 0; }
.ob-hierarchy-tree ul { margin-left: 8px; border-left: 1px solid #d5dce8; }
.ob-hierarchy-tree li { margin: 2px 0; }
.ob-hierarchy-tree summary { cursor: pointer; color: #53617a; }
.ob-hierarchy-node { vertical-align: middle; max-width: calc(100% - 1.5em); text-overflow: ellipsis; overflow: hidden; white-space: nowrap; border: 0; border-radius: 3px; background: transparent; padding: 3px 6px; color: #1b2940; font: inherit; text-align: left; cursor: default; }
.ob-hierarchy-node:focus-visible { outline: 2px solid #2756ad; outline-offset: 1px; }
.ob-hierarchy-node:hover { background: #e9f0fd; }
.ob-hierarchy-node[aria-current="true"] { color: #fff; background: #2252a1; font-weight: 600; }
.ob-hierarchy-icon { margin-right: 7px; color: #44618d; }
.ob-hierarchy-node[aria-current="true"] .ob-hierarchy-icon { color: #e5eeff; }
</style>
<script>
document.querySelector(".ob-hierarchy-window").addEventListener("dblclick", function (event) {
  const node = event.target.closest("[data-document-url]");
  if (node) window.open(node.dataset.documentUrl, "_blank", "noopener");
});
document.querySelector(".ob-hierarchy-window").addEventListener("keydown", function (event) {
  const node = event.target.closest("[data-document-url]");
  if (node && event.key === "Enter") {
    event.preventDefault();
    window.open(node.dataset.documentUrl, "_blank", "noopener");
  }
});
</script>
</body></html>
{{end}}
`
