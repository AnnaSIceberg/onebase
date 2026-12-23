package ui

import (
	"strings"

	"github.com/ivantit66/onebase/internal/metadata"
)

func appFormButtonClass(name, label string, primary bool, legacy any) string {
	if legacy == true {
		if primary {
			return "btn-primary"
		}
		return "btn-secondary"
	}
	if primary {
		return "btn-app-primary"
	}
	for _, value := range []string{label, name} {
		value = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(value)), "кн")
		switch value {
		case "записать", "сформировать", "провести", "save", "generate", "post":
			return "btn-app-primary"
		case "обнулить", "создать и провести штрафы":
			return "btn-app-danger"
		}
		for _, prefix := range []string{"удалить", "delete", "пометить на удаление", "пометитьнаудаление"} {
			if strings.HasPrefix(value, prefix) {
				return "btn-app-danger"
			}
		}
		for _, prefix := range []string{"заполнить", "пересчитать", "fill", "recalculate"} {
			if strings.HasPrefix(value, prefix) {
				return "btn-app-secondary"
			}
		}
	}
	return "btn-secondary"
}

func formButtonPrimary(el *metadata.FormElement, legacy any) bool {
	return el.Primary || (legacy != true && el.Enhanced != nil && el.Enhanced.Primary)
}

func formButtonBackground(el *metadata.FormElement, legacy any) *metadata.FormElement {
	if legacy == true || el.Enhanced == nil || el.Enhanced.Background == "" {
		return el
	}
	styled := *el
	styled.Background = el.Enhanced.Background
	return &styled
}

func formDateOnly(el *metadata.FormElement, legacy any) bool {
	return legacy != true && el.Enhanced != nil && el.Enhanced.DateOnly
}

func formTextareaRows(el *metadata.FormElement, legacy any) int {
	if legacy != true && el.Enhanced != nil && el.Enhanced.Rows > 0 {
		return el.Enhanced.Rows
	}
	if el.Rows > 0 {
		return el.Rows
	}
	return 5
}

func formGroupHorizontal(el *metadata.FormElement, legacy any) bool {
	if legacy != true && el.Enhanced != nil {
		switch el.Enhanced.Orientation {
		case "horizontal":
			return true
		case "vertical":
			return false
		}
	}
	return el.Orientation == "horizontal"
}

func enhancedTableLayout(el *metadata.FormElement, legacy any) *metadata.FormElement {
	if legacy == true || el.Enhanced == nil {
		return el
	}
	layout := *el
	if el.Enhanced.Height > 0 && el.Enhanced.Height <= metadata.FormLayoutMaxSize {
		layout.Height = el.Enhanced.Height
	}
	if el.Enhanced.Rows > 0 {
		layout.Rows = el.Enhanced.Rows
	}
	layout.FitWindow = layout.FitWindow || el.Enhanced.FitWindow
	return &layout
}

func ownFormCloseButton(name, title string) bool {
	for _, value := range []string{name, title} {
		value = strings.TrimSpace(strings.ToLower(value))
		value = strings.TrimPrefix(strings.TrimPrefix(value, "кнопка"), "кн")
		switch value {
		case "закрыть", "закрытьформу", "close", "closeform":
			return true
		}
	}
	return false
}

func hasOwnFormCloseButton(form *metadata.FormModule) bool {
	if form == nil {
		return false
	}
	found := false
	form.Walk(func(el *metadata.FormElement) bool {
		if el.Kind == metadata.FormElementButton && ownFormCloseButton(el.Name, el.TitleMap["ru"]) {
			found = true
		}
		return !found
	})
	if found {
		return true
	}
	for _, command := range unplacedCommands(form) {
		if ownFormCloseButton(command.Name, command.Title["ru"]) {
			return true
		}
	}
	return false
}

type managedHeaderButton struct {
	Element *metadata.FormElement
	Table   *metadata.FormElement
}

// tplManagedForm — шаблон рендеринга «управляемой формы» из FormModule
// (план 37, этап 3). В отличие от tplForm, который автоматически выводит
// все поля Entity подряд, этот шаблон обходит дерево FormModule.Elements
// и отрисовывает каждый элемент по его Kind: ГруппаФормы → fieldset,
// СтраницыФормы → tabs, ПолеВвода → input/select (зависит от типа поля),
// и т.д.
//
// data_path вида "Объект.Контрагент" мапится на поле объекта по имени
// "Контрагент" (отбрасываем префикс "Объект."). Префикс "Список." и другие
// реквизиты формы — пока игнорируются (заглушка), будут добавлены позже.
//
// Опциональность: managed-форма выбирается в handlers.go только если в
// Entity.Forms есть FormModule с IsManaged()==true и подходящим Kind.
// Иначе работает старая авто-форма (tplForm) — backward-compat.
func formFooterButtons(form *metadata.FormModule) []*metadata.FormElement {
	var buttons []*metadata.FormElement
	walkBrowserFormElements(form, func(visit browserFormElementVisit) {
		if visit.parentTablePart == nil && visit.element.FooterButton() {
			buttons = append(buttons, visit.element)
		}
	})
	return buttons
}

const tplManagedForm = `
{{define "managed-command-menu-style" }}
<style>
 .managed-command-menu { position: relative; align-self: flex-end; width: max-content; }
 .managed-command-menu > summary { cursor: pointer; list-style: none; }
 .managed-command-menu > summary::after { content: " ▾"; }
 .managed-command-menu > div { position: absolute; z-index: 20; min-width: max-content;
   padding: 4px; background: var(--surface, #fff); border: 1px solid var(--border, #94a3b8); border-radius: 6px; }
</style>
{{end}}
{{define "managed-element"}}
{{$el := .El}}{{$ctx := .Ctx}}
{{/* $ro — нередактируемость элемента: собственный readonly (и item_form) ИЛИ
     истинное условие readonly_when по полям записи. И то и другое приходит
     унаследованным от контейнеров-предков: наследование статического считает
     effectiveFormElementReadOnly, условного — карта ElReadOnly, которую строит
     managedFormElementStates. Скрытые контейнеры не отрисовываются; простые
     поля остаются в DOM с disabled fieldset для безопасной отправки. */}}
{{$ro := or (effectiveFormElementReadOnly $ctx.Form $el) (elReadOnly $ctx $el) (adminOnlyLocked $ctx $el) $.TableReadOnly}}
		{{/* $roUnlockable — запрет, который клиент может снять без перезагрузки (readonly_when): такой элемент несёт кнопку подбора и data-ob-fire-change даже в запертом состоянии, иначе после разблокировки работать нечем (#1612). */}}
		{{$roUnlockable := and (not (adminOnlyLocked $ctx $el)) (or (not $ro) (ne $el.ReadOnlyWhen ""))}}
{{$effectiveReq := effectiveFormElementRequired $ctx.Entity $el}}{{$req := nativeFormElementRequired $ctx.Entity $el}}
{{/* Кнопка, скрытая hidden_when при отрисовке, рисуется с display:none, а не пропускается: иначе после события формы, снявшего условие, показать её нечем — «Утвердить» после «ОК» появлялась только при повторном открытии. Остальные виды пока пропускаются (поля — #1914). Защитой hidden_when не служит: событие кнопки сервер принимает и без неё в разметке. */}}
{{if eq $el.View "hidden"}}
  {{if and $ctx.IsProcessor (not $.HeaderPass) (not $.FooterPass) (not $.TableName) (not $ro) (not (elHidden $ctx $el))}}
    {{with processorHiddenParamName $ctx.Processor $ctx.Form $el}}<input type="hidden" name="{{.}}" value="{{index $ctx.Values .}}">{{end}}
  {{end}}
{{else if and $ctx.IsProcessor (not $ctx.IsResultForm) (not $ctx.LegacyEntityUI) (eq (str $el.Kind) "Кнопка") (ownFormCloseButton $el.Name (fieldTitleRU $el.TitleMap $el.Name))}}
{{else if and $ctx.IsProcessor $el.FooterButton (not $.FooterPass)}}
{{else if and $.HeaderPass (ne (str $el.Kind) "Кнопка") (ne (str $el.Kind) "Аудиоплеер")}}
  {{/* Поле в строке команд — только чтение, «Подпись: значение» одной строкой.
       Сам контрол остаётся в теле формы (скрыт стилем строки команд): с ним
       работают запись, события и hidden_when, а зеркало берёт у него значение
       и видимость (obRefreshHeaderFields). */}}
  {{if not (elHidden $ctx $el)}}<span class="ob-header-field" data-ob-header-field="{{$el.Name}}"><span class="ob-header-field-label">{{fieldTitleRU $el.TitleMap (dpField $el.DataPath)}}:</span> <span class="ob-header-field-value">{{index $ctx.Values (dpField $el.DataPath)}}</span></span>{{end}}
{{else if and (elHidden $ctx $el) (ne (str $el.Kind) "Кнопка") (ne (str $el.Kind) "Аудиоплеер")}}
{{else if and $el.WorkbookSavePicker (eq (str $el.Kind) "ПолеФормы")}}
  {{if $ctx.WorkbookPickerID}}
  {{$suggestionField := dpField $el.DataPath}}
  <div class="form-group" data-ob-workbook-picker="{{$ctx.WorkbookPickerID}}"{{if $suggestionField}} data-ob-workbook-field="{{$suggestionField}}"{{end}} style="{{elLayout $el}}">
    <label for="ob-workbook-name">{{fieldTitleRU $el.TitleMap $el.Name}}</label>
    <div style="display:flex;align-items:center;gap:4px">
      <input id="ob-workbook-name" type="text" data-ob-workbook-name value="{{if $suggestionField}}{{index $ctx.Values $suggestionField}}{{else}}{{$el.WorkbookSavePicker}}{{end}}" readonly>
      <button type="button" class="btn btn-secondary" data-ob-workbook-choose title="{{t $ctx.Lang "Выбрать файл"}}" aria-label="{{t $ctx.Lang "Выбрать файл"}}"{{if $ro}} disabled{{end}}>…</button>
    </div>
  </div>
  {{end}}
{{else if eq (str $el.Kind) "ГруппаФормы"}}
  {{if eq $el.View "menu"}}{{template "managed-command-menu-style"}}
  <details class="managed-command-menu" data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}} style="{{if elHidden $ctx $el}}display:none;{{end}}{{elLayout $el}}">
    <summary class="btn">{{fieldTitleRU $el.TitleMap $el.Name}}</summary>
    <div>{{range $el.Children}}{{template "managed-element" (dict "El" . "Ctx" $ctx)}}{{end}}</div>
  </details>
  {{else}}
  <fieldset class="form-group-box{{if and (not $ctx.LegacyEntityUI) $el.Enhanced $el.Enhanced.Compact}} ob-compact-section{{end}}{{if and (not $ctx.LegacyEntityUI) $el.Enhanced $el.Enhanced.CompactLabels}} ob-compact-labels{{end}}{{if formGroupHorizontal $el $ctx.LegacyEntityUI}} managed-group-horizontal{{end}}{{if $el.ScrollX}} managed-group-scrollx{{end}}{{if $el.CompactRow}} managed-group-compact-row{{end}}{{if elEqualColumns $ctx $el}} ob-equal-columns{{end}}{{if $el.EqualColumnsWhen}} ob-equal-columns-conditional{{end}}{{if $el.Frameless}} ob-group-plain{{end}}"{{if $el.FitWindow}} data-ob-fit-group="1"{{end}}{{if hasHandler $el "ПослеОткрытия"}} data-ob-after-open="{{$el.Name}}"{{end}} data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}}{{if $el.HiddenWhen}} data-ob-hidden-group="1"{{if elHiddenStyle $ctx $el}} disabled{{end}}{{end}} style="{{elHiddenStyle $ctx $el}}{{if $el.Frameless}}border:0;padding:0;margin:0;min-width:0;{{else}}border:1px solid var(--ob-form-standard-border,#e2e8f0);border-radius:8px;padding:12px 14px;margin-bottom:14px;{{elGroupBorderColor $el}}{{end}}{{elPanelBackground $el}}{{elLayout $el}}">
    {{/* frame: false — только раскладка: без рамки, отступов и заголовка. */}}
    {{if and $el.TitleMap (not $el.Frameless)}}<legend class="ob-group-title" style="{{groupTitleStyle $ctx.Form}}padding:0 6px;font-size:13px">{{fieldTitleRU $el.TitleMap $el.Name}}</legend>{{end}}
    <div class="managed-group-body">
      {{range $el.Children}}{{template "managed-element" (dict "El" . "Ctx" $ctx)}}{{end}}
    </div>
  </fieldset>
  {{end}}
{{else if eq (str $el.Kind) "СтраницыФормы"}}
  {{/* CSS активной вкладки вынесен в стиль managed-форм (см. в конце шаблона)
       чтобы inline-style не побеждал .active по приоритету. */}}
  {{/* Страницы отбираются заранее: скрытая hidden_when вкладка не даёт ни
       кнопки, ни содержимого, а нумерация оставшихся обязана быть сплошной —
       кнопка и содержимое связаны индексом, и активна всегда нулевая. */}}
  {{$pages := visibleFormPages $ctx $el}}
  {{$first := -1}}
  {{range $i, $page := $pages}}{{if and (eq $first -1) (not (elHidden $ctx $page))}}{{$first = $i}}{{end}}{{end}}
  {{/* data-ob-tab-path — якорь страницы для пересчёта hidden_when после
       события формы: своего data-ob-el-path у страницы набора нет, её
       представляют кнопка закладки и содержимое (managed.js,
       obManagedSetPageHidden). */}}
  {{/* ПриСменеСтраницы: клиент шлёт событие набору со щелчком по закладке
       и именем открытой страницы (data-tab-page) — только если обработчик
       объявлен, иначе переключение остаётся чисто клиентским. */}}
  {{/* equal_height — область страниц высотой с самую высокую (obEqualizeTabs);
       fit_window — страницы занимают остаток окна, рамка формы без прокрутки (obFitTabsToWindow);
       height — постоянная высота набора, длинная страница прокручивается внутри. */}}
  {{$enhancedGrow := and (not $ctx.LegacyEntityUI) $el.Enhanced $el.Enhanced.Grow}}
  <div class="managed-tabs{{if and (not $ctx.LegacyEntityUI) $el.Enhanced $el.Enhanced.Compact}} ob-compact-section{{end}}{{if elFill $el}} managed-tabs-fill{{end}}{{if $enhancedGrow}} ob-managed-tabs-grow{{end}}" data-tabs="{{$el.Name}}"{{if $el.EqualHeight}} data-ob-equal-height="1"{{end}}{{if $el.FitWindow}} data-ob-fit-window="1"{{end}}{{if hasHandler $el "ПриСменеСтраницы"}} data-ob-fire-pagechange="{{$el.Name}}"{{end}} style="border:1px solid var(--ob-form-standard-border,#e2e8f0);border-radius:8px;padding:12px 14px;margin-bottom:14px;{{elPanelBackground $el}}{{elLayout $el}}{{if $enhancedGrow}}flex:1 1 0;min-width:0;{{end}}">
    <div class="managed-tab-headers" style="display:flex;gap:2px;border-bottom:2px solid var(--ob-form-standard-border,#e2e8f0);margin-bottom:12px">
      {{range $i, $page := $pages}}
        <button type="button" class="managed-tab-btn{{if eq $i $first}} active{{end}}" data-tab-idx="{{$i}}" data-tab-page="{{$page.Name}}"{{if $page.TabShowDisabled}} data-ob-tab-show-disabled="1"{{if elHidden $ctx $page}} disabled{{end}}{{end}}{{with elPath $ctx $page}} data-ob-tab-path="{{.}}"{{end}}{{with tabTitleStyle $el $page $ctx.FormTabContrast}} style="{{.}}"{{end}} data-ob-readonly-navigation="1">
          {{fieldTitleRU $page.TitleMap $page.Name}}
        </button>
      {{end}}
    </div>
    {{range $i, $page := $pages}}
      <div class="managed-tab-content" data-tab-content="{{$i}}" style="display:{{if eq $i $first}}{{if $el.EqualHeight}}flow-root{{else}}block{{end}}{{else}}none{{end}}{{with elLayout $page}};{{.}}{{end}}">
        {{$pageContext := disabledTabBodyContext $ctx $page}}{{range $page.Children}}{{template "managed-element" (dict "El" . "Ctx" $pageContext)}}{{end}}
      </div>
    {{end}}
  </div>
{{else if eq (str $el.Kind) "Страница"}}
  {{/* Отдельная страница вне набора СтраницыФормы (её можно добавить на холсте) —
       рендерим как именованный блок с детьми, а не «рендеринг не реализован». */}}
  <fieldset class="form-group-box" data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}} style="border:1px solid var(--ob-form-standard-border,#e2e8f0);border-radius:8px;padding:12px 14px;margin-bottom:14px;{{elLayout $el}}">
    {{if $el.TitleMap}}<legend class="ob-group-title" style="{{groupTitleStyle $ctx.Form}}padding:0 6px;font-size:13px">{{fieldTitleRU $el.TitleMap $el.Name}}</legend>{{end}}
    {{range $el.Children}}{{template "managed-element" (dict "El" . "Ctx" $ctx)}}{{end}}
  </fieldset>
{{else if eq (str $el.Kind) "ПолеКода"}}
  {{$fn := dpField $el.DataPath}}
  {{$hChg := hasHandler $el "ПриИзменении"}}
  {{/* textarea — рабочее поле формы: без JS редактирование остаётся возможным
       (прогрессивное улучшение, как у richtext/Quill). Редактор монтируется на
       соседний .code-editor и синхронизирует текст обратно в textarea. После
       монтирования textarea скрыта, поэтому native required здесь не ставим:
       браузер не умеет сфокусировать скрытый invalid-контрол; соответствующая
       серверная проверка обязательности всё равно действует. */}}
  <div class="form-group{{if elFill $el}} ob-el-fill{{end}}{{if $el.TextBold}} ob-text-bold{{end}}" data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}}{{with elLayout $el}} style="{{.}}"{{end}}>
    <label>{{fieldTitleRU $el.TitleMap $fn}}{{if $effectiveReq}} <span style="color:#dc2626">*</span>{{end}}{{if and $el.Hint (not $el.HintInline)}} <span class="ob-hint" title="{{$el.Hint}}" aria-label="{{$el.Hint}}">ⓘ</span>{{end}}</label>
    <textarea name="{{$fn}}" autocomplete="off" class="code-field" rows="12" spellcheck="false"
      style="width:100%;font-family:ui-monospace,SFMono-Regular,Consolas,monospace;font-size:13px"
      {{if $el.AccessKey}}accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} readonly{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>{{index $ctx.Values $fn}}</textarea>
    {{if not $ro}}<div class="code-editor" data-code-language="{{if $el.Language}}{{$el.Language}}{{else}}plaintext{{end}}" style="height:320px;border:1px solid #e2e8f0;border-radius:8px"></div>{{end}}
    {{if and $el.Hint $el.HintInline}}<small style="color:#94a3b8;font-size:11px">{{$el.Hint}}</small>{{end}}
  </div>
{{else if and (eq (str $el.Kind) "ПолеВвода") (or (eq $el.View "text") (eq $el.View "text-strong"))}}
  {{/* view: text / text-strong — значение реквизита текстом с подписью сверху,
       как поля прежнего диалога сообщения 1С. Только чтение; значение уходит
       с формой без изменений (скрытый input), ответ события обновляет текст. */}}
  {{$fn := dpField $el.DataPath}}{{$v := index $ctx.Values $fn}}
  <div class="form-group ob-view-text{{if elTextColor $el}} ob-text-colored{{end}}" data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}}{{with cssJoin (elLayoutEx $ctx $el) (elTextColor $el)}} style="{{.}}"{{end}}>
    {{if not $el.TitleHidden}}<div class="ob-view-text-label"{{with fieldLabelStyle $el}} style="{{.}}"{{end}}>{{fieldTitleRU $el.TitleMap $fn}}</div>{{end}}
    <div class="ob-view-text-value" data-ob-value="{{$fn}}" style="font-size:{{if eq $el.View "text-strong"}}16px;font-weight:700{{else}}14px{{end}}">{{$v}}</div>
    <input type="hidden" name="{{$fn}}" value="{{$v}}">
  </div>
{{else if eq (str $el.Kind) "ПолеТабличногоДокумента"}}
  <div class="form-group"{{if $el.FitWindow}} data-ob-fit-grid="1"{{end}} data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}}>
    <div data-ob-tabular-progress-status role="status" hidden><span aria-hidden="true">⌛</span> <span data-ob-tabular-percent>0%</span></div>
    <iframe data-ob-tabular-field="{{dpField $el.DataPath}}"{{if and $el.TabularResultTab (not $ctx.LegacyEntityUI)}} data-ob-tabular-result-tab{{end}} title="{{fieldTitleRU $el.TitleMap (dpField $el.DataPath)}}" style="width:100%;height:{{if $el.FitWindow}}100%;vertical-align:top{{else}}480px{{end}};border:1px solid #cbd5e1" hidden></iframe>
  </div>
  <script src="/static/tabular.js"></script>
{{else if eq (str $el.Kind) "ПолеВвода"}}
  {{$fn := dpField $el.DataPath}}
  {{$f := fieldByName $ctx.Entity $fn}}
  {{$hChg := hasHandler $el "ПриИзменении"}}
  {{$choiceCtx := managedChoiceContext $ctx $el}}
  {{$fcVars := elFieldColorVars $el}}{{if $el.HiddenWhen}}<fieldset class="form-group ob-managed-control{{if elFill $el}} ob-el-fill{{end}}{{if $el.TextBold}} ob-text-bold{{end}}{{elFieldColorClass $el}}{{if elTextColor $el}} ob-text-colored{{end}}" data-ob-el="{{$el.Name}}" data-ob-control-fieldset="1"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}}{{if elHiddenStyle $ctx $el}} disabled{{end}}{{$lay := elLayoutEx $ctx $el}}{{$tc := elTextColor $el}}{{if or $lay $fcVars $tc}} style="{{$lay}}{{$fcVars}}{{$tc}}"{{end}}>{{else}}<div class="form-group{{if elFill $el}} ob-el-fill{{end}}{{if $el.TextBold}} ob-text-bold{{end}}{{elFieldColorClass $el}}{{if elTextColor $el}} ob-text-colored{{end}}" data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}}{{$lay := elLayout $el}}{{$tc := elTextColor $el}}{{if or $lay $fcVars $tc}} style="{{$lay}}{{$fcVars}}{{$tc}}"{{end}}>{{end}}
    {{$numberWithoutTitle := and $el.TitleHidden $f (eq (str $f.Type) "number")}}
    {{$refWithoutTitle := and $el.TitleHidden $f (isRef (str $f.Type))}}
    <label{{if $numberWithoutTitle}} class="ob-field-label-hidden" for="managed-number-{{$el.Name}}"{{else if $refWithoutTitle}} class="ob-field-label-hidden" for="ref-{{$fn}}"{{else if $el.TitleHidden}} class="ob-field-label-hidden"{{end}}{{with fieldLabelStyle $el}} style="{{.}}"{{end}}>{{fieldTitleRU $el.TitleMap $fn}}{{if $effectiveReq}} <span style="color:#dc2626">*</span>{{end}}{{if and $el.Hint (not $el.HintInline)}} <span class="ob-hint" title="{{$el.Hint}}" aria-label="{{$el.Hint}}">ⓘ</span>{{end}}</label>
    {{if $f}}
      {{if isRef (str $f.Type)}}
        <div class="managed-control-row" style="display:flex;gap:6px;align-items:center">
          {{$refOpts := managedRefOptions $ctx $el $fn}}
          <select class="managed-fill-control" id="ref-{{$fn}}" name="{{$fn}}"{{elHintAttrs $ctx $el ""}} style="flex:1{{if $el.ChoiceStyleValue}}{{choiceValueCSS $refOpts (index $ctx.Values $fn)}}{{end}}"{{if $el.ChoiceStyleValue}} data-ob-choice-style-value="1" data-ob-base-style="flex:1"{{end}} data-ref-entity="{{$f.RefEntity}}"{{with $el.ReferencePage}} data-ref-page="{{.}}"{{end}}{{refPickAttrs false (firstBool $el.ChoiceShowDeleted $f.ChoiceShowDeleted)}}{{if $ctx.RefFilter}}{{with index $ctx.RefFilter $fn}} data-ref-filter="{{.}}"{{end}}{{end}}{{if $choiceCtx}} data-ref-choice-context="{{$choiceCtx}}"{{end}}{{if choiceDropdownCollapsed $el}} data-ref-choice-dropdown="false"{{end}}{{if $el.ChoiceContext}} data-ref-context="{{choiceContextJSON $el}}" data-ref-element="{{$el.Name}}" data-ref-source-entity="{{$ctx.Entity.Name}}"{{end}}{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if and ($f.InlineCreateEnabled false) (refWriteAllowed $ctx.RefWriteAccess $f.RefEntity)}} data-ref-allow-create="1"{{end}}{{if $ro}} disabled{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>
            <option value="">{{if choiceDropdownCollapsed $el}}{{else if $ro}}—{{else}}— выбрать —{{end}}</option>
            {{range $refOpts}}
            <option value="{{index . "id"}}"{{refOptionStyle .}}{{if index . "_choice_outside_filter"}} data-ob-choice-outside-filter="1"{{end}} {{if eq (index . "id") (index $ctx.Values $fn)}}selected{{else}}{{refOptionDisabled .}}{{end}}>{{index . "_label"}}</option>
            {{end}}
          </select>
          {{/* Нередактируемому полю кнопка подбора не нужна — выбирать нечего, а
               серая «…» рядом заставляет читать значение как незаполненный ввод.
               «Открыть карточку» остаётся и остаётся РАБОЧЕЙ: посмотреть связанный
               объект — не редактирование, и на readonly-поле это как раз то, что
               нужно (открыть звонок, клиента, документ-основание). */}}
          {{/* Кнопки привязаны к select этой копии элемента: общий ref-{{$fn}}
               может сначала встретиться у скрытой по hidden_when копии. */}}
          {{if $roUnlockable}}
          <button type="button" data-ob-ref-picker="closest" style="padding:8px 12px;border:1px solid #e2e8f0;border-radius:7px;background:#f8fafc;cursor:pointer;font-size:13px">…</button>
          {{if choiceDropdownCollapsed $el}}{{/* Без выпадающего списка очистить поле больше нечем: пункт «— выбрать —» был в самом списке. */}}
          <button type="button" data-ob-ref-clear="closest" title="Очистить (Shift+F4)" style="padding:8px 10px;border:1px solid #e2e8f0;border-radius:7px;background:#f8fafc;cursor:pointer;font-size:13px">✕</button>
          {{end}}
          {{end}}
          {{if and (or (not $ro) (index $ctx.Values $fn)) (not (hideRefCard $ctx $el)) (refHasCard $f.RefEntity)}}
          <button type="button" data-ob-ref-current="closest" data-ob-readonly-navigation="1" style="padding:8px 12px;border:1px solid #e2e8f0;border-radius:7px;background:#f8fafc;cursor:pointer;font-size:13px" title="Открыть карточку">🔍</button>
          {{end}}
          {{if or $ro $el.ReadOnlyWhen}}{{/* план 181C/#1672: disabled select браузер не отправляет — зеркало возит значение записи (см. managed.js) */}}<input type="hidden" name="{{$fn}}" value="{{index $ctx.Values $fn}}" id="ro-mirror-{{$fn}}" data-ob-ro-mirror="1"{{if not $ro}} disabled{{end}}>{{end}}
        </div>
      {{else if isEnum (str $f.Type)}}
        <select name="{{$fn}}"{{elHintAttrs $ctx $el ""}}{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} disabled{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>
          <option value="">{{if $ro}}—{{else}}— выбрать —{{end}}</option>
          {{range index $ctx.EnumOptions $fn}}
          <option value="{{.Value}}" {{if eq .Value (index $ctx.Values $fn)}}selected{{end}}>{{.Label}}</option>
          {{end}}
        </select>
        {{if or $ro $el.ReadOnlyWhen}}<input type="hidden" name="{{$fn}}" value="{{index $ctx.Values $fn}}" id="ro-mirror-{{$fn}}" data-ob-ro-mirror="1"{{if not $ro}} disabled{{end}}>{{end}}
      {{else if or (eq (str $f.Type) "date") (and (eq (str $f.Type) "string") (formDateOnly $el $ctx.LegacyEntityUI))}}
        {{$dateOnly := formDateOnly $el $ctx.LegacyEntityUI}}
        <input {{if $dateOnly}}type="date"{{else}}type="datetime-local" step="1"{{end}} name="{{$fn}}"{{elHintAttrs $ctx $el ""}} value="{{if $dateOnly}}{{dateOnlyValue (index $ctx.Values $fn)}}{{else}}{{index $ctx.Values $fn}}{{end}}"{{if gt $el.DeadlineWarn 0}} data-ob-deadline="{{$el.DeadlineWarn}}"{{end}}{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} readonly{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>
      {{else if eq (str $f.Type) "bool"}}
        <select name="{{$fn}}"{{elHintAttrs $ctx $el ""}}{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} disabled{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>
          <option value="false" {{if eq (index $ctx.Values $fn) "false"}}selected{{end}}>Нет</option>
          <option value="true" {{if eq (index $ctx.Values $fn) "true"}}selected{{end}}>Да</option>
        </select>
        {{if or $ro $el.ReadOnlyWhen}}<input type="hidden" name="{{$fn}}" value="{{index $ctx.Values $fn}}" id="ro-mirror-{{$fn}}" data-ob-ro-mirror="1"{{if not $ro}} disabled{{end}}>{{end}}
      {{else if eq (str $f.Type) "number"}}
        <input type="text" autocomplete="off" inputmode="decimal" pattern="[+-]?([0-9]+([.,][0-9]+)?|[.,][0-9]+)"{{if $numberWithoutTitle}} id="managed-number-{{$el.Name}}"{{end}} name="{{$fn}}" value="{{index $ctx.Values $fn}}"{{elHintAttrsOr $ctx $el "Введите число; десятичный разделитель — запятая или точка"}}{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} readonly{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>
      {{else if isRichText (str $f.Type)}}
        {{/* textarea — скрытое form-backing поле; Quill (этап 2) монтируется на
             .richtext-editor и синхронизирует HTML обратно перед submit. Без JS
             textarea остаётся рабочим (прогрессивное улучшение). Native required
             не ставим: после запуска Quill backing textarea скрыта; соответствующая
             проверка обязательности остаётся на серверной границе записи. */}}
        <textarea name="{{$fn}}" autocomplete="off" class="richtext-field" rows="8" style="width:100%"{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} readonly{{end}}>{{index $ctx.Values $fn}}</textarea>
        {{if not $ro}}<div class="richtext-editor"></div>{{end}}
      {{else if isImage (str $f.Type)}}
        {{/* Поле-картинка (image): скрытый input хранит ссылку (UUID), превью +
             загрузка/очистка — зеркало автоген-формы (templates.go, ветка isImage).
             Эндпоинт общий: POST /ui/<kind>/<name>/_image, показ — /ui/_image/<uuid>.
             JS (data-ob-image-upload / data-ob-image-clear) уже поддерживает эту
             разметку. Без JS остаётся скрытый input — значение не теряется. */}}
        {{$iv := index $ctx.Values $fn}}{{$legacy := legacyRecordImageURL $ctx.Entity $fn $ctx.ID $ctx.Values}}
        {{$imageLabel := $f.DisplayName $ctx.Lang}}{{if $el.TitleMap}}{{$imageLabel = fieldTitleRU $el.TitleMap $imageLabel}}{{end}}
        <div class="img-field" data-ob-image-field="{{$fn}}"{{if $legacy}} data-ob-image-fallback="{{$legacy}}"{{end}} data-ob-image-label="{{$imageLabel}}">
          <input type="hidden" name="{{$fn}}" value="{{$iv}}">
          <div class="img-preview"{{if not (or $iv $legacy)}} style="display:none"{{end}}><button type="button"{{if not (isImageRef $iv)}} disabled{{end}} data-ob-image-view data-ob-readonly-navigation="1" data-ob-image-ref="{{$iv}}" aria-label="{{$imageLabel}}"><img src="{{if $iv}}/ui/_image/{{$iv}}{{else}}{{$legacy}}{{end}}" alt="{{$imageLabel}}"></button></div>
          {{if and (not $ro) $ctx.CanWrite}}
          <div class="img-actions">
            <label class="btn btn-sm btn-secondary">{{t $ctx.Lang "Загрузить…"}}<input type="file" accept="image/*" style="display:none" data-ob-image-upload="/ui/{{lower (str $ctx.Entity.Kind)}}/{{lower $ctx.Entity.Name}}/_image"></label>
            <button type="button" class="btn btn-sm img-clear-btn" data-ob-image-clear{{if not $iv}} style="display:none"{{end}}>{{t $ctx.Lang "Очистить"}}</button>
          </div>
          {{end}}
        </div>
      {{else if and (eq (str $el.Type) "file") $ctx.IsProcessor (processorBinaryParam $ctx.Processor $fn)}}
        {{/* Параметр обработки type: binary — настоящее поле файла (см. ветку ниже). */}}
        {{$bp := processorBinaryParam $ctx.Processor $fn}}
        <input class="managed-fill-control" type="file" name="{{$fn}}" data-ob-binary-file="{{$el.Name}}"{{if $bp.Multiple}} multiple{{end}}{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} disabled{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>
      {{else if eq (str $el.Type) "file"}}
        <div class="managed-control-row" style="display:flex;gap:6px;align-items:center">
          <input class="managed-fill-control" type="text" name="{{$fn}}" id="file-path-{{$el.Name}}" placeholder="Путь к файлу или выберите …" style="flex:1"{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} readonly{{end}}>
          {{if not $ro}}
          <textarea name="{{if $ctx.IsProcessor}}{{processorFileContentName $ctx.Processor $fn}}{{else}}_fc_{{$fn}}{{end}}" id="file-content-{{$el.Name}}" data-ob-file-content-for="{{$fn}}" data-ob-file-path="file-path-{{$el.Name}}" style="display:none"></textarea>
          <input type="file" id="file-pick-{{$el.Name}}" style="display:none" data-ob-file-pick-path="file-path-{{$el.Name}}" data-ob-file-pick-content="file-content-{{$el.Name}}">
          <button type="button" data-ob-file-trigger="file-pick-{{$el.Name}}" style="padding:8px 12px;border:1px solid #e2e8f0;border-radius:7px;background:#f8fafc;cursor:pointer;font-size:13px;white-space:nowrap" title="Выбрать файл">…</button>
          {{end}}
        </div>
      {{else if $el.Multiline}}
        <textarea name="{{$fn}}"{{elHintAttrs $ctx $el ""}} autocomplete="off" rows="{{formTextareaRows $el $ctx.LegacyEntityUI}}" style="width:100%"{{if $el.Conceal}} disabled data-ob-concealed{{end}}{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} readonly{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>{{index $ctx.Values $fn}}</textarea>
      {{else}}
        <input type="text" autocomplete="{{inputAutocomplete $el}}" name="{{$fn}}" value="{{index $ctx.Values $fn}}"{{if and $ctx.ProtectedFields (index $ctx.ProtectedFields $fn)}} data-ob-protected{{end}}{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} readonly{{end}}{{if $el.Mask}} pattern="{{$el.Mask}}" data-ob-form-mask{{end}}{{if gt $el.DeadlineWarn 0}} data-ob-deadline="{{$el.DeadlineWarn}}"{{end}}{{if $el.Conceal}} disabled data-ob-concealed{{end}}{{if $el.InputMask}} data-ob-input-mask="{{$el.InputMask}}" placeholder="{{inputMaskHint $el.InputMask}}"{{if inputMaskDigitsOnly $el.InputMask}} inputmode="numeric"{{end}}{{end}}{{elHintAttrs $ctx $el ""}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>
      {{end}}
    {{else if and (eq (str $el.Type) "file") $ctx.IsProcessor (processorBinaryParam $ctx.Processor $fn)}}
      {{/* Параметр обработки type: binary — настоящее поле файла: байты уходят
           multipart-ом и при «Выполнить», и в событии формы (obFire). Путь и
           содержимое через скрытое текстовое поле здесь не годятся — двоичный
           файл в тексте портится. multiple: true — пачка файлов. */}}
      {{$bp := processorBinaryParam $ctx.Processor $fn}}
      <input class="managed-fill-control" type="file" name="{{$fn}}" data-ob-binary-file="{{$el.Name}}"{{if $bp.Multiple}} multiple{{end}}{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} disabled{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>
    {{else if eq (str $el.Type) "file"}}
      {{/* Поле не найдено в Entity, но элемент объявлен как file */}}
      <div class="managed-control-row" style="display:flex;gap:6px;align-items:center">
        <input class="managed-fill-control" type="text" name="{{$fn}}" id="file-path-{{$el.Name}}" placeholder="Путь к файлу или выберите …" style="flex:1"{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} readonly{{end}}>
        {{if not $ro}}
        <textarea name="{{if $ctx.IsProcessor}}{{processorFileContentName $ctx.Processor $fn}}{{else}}_fc_{{$fn}}{{end}}" id="file-content-{{$el.Name}}" data-ob-file-content-for="{{$fn}}" data-ob-file-path="file-path-{{$el.Name}}" style="display:none"></textarea>
        <input type="file" id="file-pick-{{$el.Name}}" style="display:none" data-ob-file-pick-path="file-path-{{$el.Name}}" data-ob-file-pick-content="file-content-{{$el.Name}}">
        <button type="button" data-ob-file-trigger="file-pick-{{$el.Name}}" style="padding:8px 12px;border:1px solid #e2e8f0;border-radius:7px;background:#f8fafc;cursor:pointer;font-size:13px;white-space:nowrap" title="Выбрать файл">…</button>
        {{end}}
      </div>
    {{else}}
      {{$attr := attrByName $ctx.Form $fn}}
      {{if and $attr (isImage $attr.TypeRef)}}
        {{/* Картинка-реквизит формы (save:false) — тот же просмотрщик, что у
             image-поля объекта; UUID остаётся состоянием формы, не документа. */}}
        {{$iv := index $ctx.Values $fn}}{{$imageLabel := fieldTitleRU $el.TitleMap $fn}}
        <div class="img-field" data-ob-image-field="{{$fn}}" data-ob-image-label="{{$imageLabel}}">
          <input type="hidden" name="{{$fn}}" value="{{$iv}}">
          <div class="img-preview"{{if not $iv}} style="display:none"{{end}}><button type="button"{{if not (isImageRef $iv)}} disabled{{end}} data-ob-image-view data-ob-readonly-navigation="1" data-ob-image-ref="{{$iv}}" aria-label="{{$imageLabel}}"><img src="{{if $iv}}/ui/_image/{{$iv}}{{end}}" alt="{{$imageLabel}}"></button></div>
          <a class="btn btn-sm btn-secondary" data-ob-image-download data-ob-readonly-navigation="1" download{{if isImageRef $iv}} href="/ui/_image/{{$iv}}?download=1"{{else}} style="display:none"{{end}}>{{t $ctx.Lang "Скачать"}}</a>
          {{if and (not $ro) $ctx.CanWrite}}
          <div class="img-actions">
            <label class="btn btn-sm btn-secondary">{{t $ctx.Lang "Загрузить…"}}<input type="file" accept="image/*" style="display:none" data-ob-image-upload="/ui/{{lower (str $ctx.Entity.Kind)}}/{{lower $ctx.Entity.Name}}/_image"></label>
            <button type="button" class="btn btn-sm img-clear-btn" data-ob-image-clear{{if not $iv}} style="display:none"{{end}}>{{t $ctx.Lang "Очистить"}}</button>
          </div>
          {{end}}
        </div>
      {{else if and $attr (attrRefEntity $attr.TypeRef) (or (managedHasRefOptions $ctx $el $fn) $choiceCtx)}}
        {{/* Реквизит формы ссылочного типа — рабочий пикер выбора (фикс B): select
             из вариантов справочника (mergeFormLocalRefOptions) + кнопка подбора.
             Проверяем наличие подготовленного источника, а не число вариантов:
             страница справочника может быть пустой. Без поддержанного источника
             остаётся прежний текстовый ввод со значением. */}}
        <div class="managed-control-row" style="display:flex;gap:6px;align-items:center">
          {{$refOpts := managedRefOptions $ctx $el $fn}}
          <select class="managed-fill-control" id="ref-{{$fn}}" name="{{$fn}}" style="flex:1{{if $el.ChoiceStyleValue}}{{choiceValueCSS $refOpts (index $ctx.Values $fn)}}{{end}}"{{if $el.ChoiceStyleValue}} data-ob-choice-style-value="1" data-ob-base-style="flex:1"{{end}} data-ref-entity="{{attrRefEntity $attr.TypeRef}}"{{with $el.ReferencePage}} data-ref-page="{{.}}"{{end}}{{elHintAttrs $ctx $el ""}}{{refPickAttrs false $el.ChoiceShowDeleted}}{{if $ctx.RefFilter}}{{with index $ctx.RefFilter $fn}} data-ref-filter="{{.}}"{{end}}{{end}}{{if $choiceCtx}} data-ref-choice-context="{{$choiceCtx}}"{{end}}{{if choiceDropdownCollapsed $el}} data-ref-choice-dropdown="false"{{end}}{{if $el.ChoiceContext}} data-ref-context="{{choiceContextJSON $el}}" data-ref-element="{{$el.Name}}" data-ref-source-entity="{{$ctx.Entity.Name}}"{{end}}{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} disabled{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>
            <option value="">{{if choiceDropdownCollapsed $el}}{{else if $ro}}—{{else}}— выбрать —{{end}}</option>
            {{range $refOpts}}
            <option value="{{index . "id"}}"{{refOptionStyle .}}{{if index . "_choice_outside_filter"}} data-ob-choice-outside-filter="1"{{end}} {{if eq (index . "id") (index $ctx.Values $fn)}}selected{{else}}{{refOptionDisabled .}}{{end}}>{{index . "_label"}}</option>
            {{end}}
          </select>
          <button type="button" data-ob-ref-picker="closest"{{if $ro}} disabled{{end}} style="padding:8px 12px;border:1px solid #e2e8f0;border-radius:7px;background:#f8fafc;cursor:pointer;font-size:13px">…</button>
          {{if choiceDropdownCollapsed $el}}{{/* Без выпадающего списка очистить поле больше нечем: пункт «— выбрать —» был в самом списке. */}}
          <button type="button" data-ob-ref-clear="closest"{{if $ro}} disabled{{end}} title="Очистить (Shift+F4)" style="padding:8px 10px;border:1px solid #e2e8f0;border-radius:7px;background:#f8fafc;cursor:pointer;font-size:13px">✕</button>
          {{end}}
          {{if and (or (not $ro) (index $ctx.Values $fn)) (not (hideRefCard $ctx $el)) (refHasCard (attrRefEntity $attr.TypeRef))}}
          <button type="button" data-ob-ref-current="closest" data-ob-readonly-navigation="1" style="padding:8px 12px;border:1px solid #e2e8f0;border-radius:7px;background:#f8fafc;cursor:pointer;font-size:13px" title="Открыть карточку">🔍</button>
          {{end}}
        </div>
      {{else if $attr}}
        {{/* Объявленный скалярный реквизит формы — обычное поле ввода. Жёлтая
             подсветка ниже адресована ОПЕЧАТКЕ в data_path; штатный реквизит
             формы работает полноценно (обработчик читает его голым именем и как
             Объект.<Реквизит>), и предупреждать о нём не о чем. */}}
        {{if $el.Multiline}}
        {{/* multiline: true у реквизита формы — многострочное поле, как у реквизита объекта. */}}
        <textarea name="{{$fn}}"{{elHintAttrs $ctx $el ""}} autocomplete="off" rows="{{formTextareaRows $el $ctx.LegacyEntityUI}}" style="width:100%"{{if and $ctx.ProtectedFields (index $ctx.ProtectedFields $fn)}} data-ob-protected{{end}}{{if $el.Conceal}} disabled data-ob-concealed{{end}}{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} readonly{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>{{index $ctx.Values $fn}}</textarea>
        {{else}}
        <input type="text" autocomplete="{{inputAutocomplete $el}}" name="{{$fn}}" value="{{index $ctx.Values $fn}}"{{if and $ctx.ProtectedFields (index $ctx.ProtectedFields $fn)}} data-ob-protected{{end}}{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} readonly{{end}}{{if $el.Mask}} pattern="{{$el.Mask}}" data-ob-form-mask{{end}}{{if gt $el.DeadlineWarn 0}} data-ob-deadline="{{$el.DeadlineWarn}}"{{end}}{{if $el.Conceal}} disabled data-ob-concealed{{end}}{{if $el.InputMask}} data-ob-input-mask="{{$el.InputMask}}" placeholder="{{inputMaskHint $el.InputMask}}"{{if inputMaskDigitsOnly $el.InputMask}} inputmode="numeric"{{end}}{{end}}{{elHintAttrs $ctx $el ""}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>
        {{end}}
      {{else}}
        {{/* Ни поля сущности, ни реквизита формы с таким именем — почти всегда
             опечатка в data_path: подсвечиваем, чтобы это не осталось незамеченным. */}}
        <input type="text" name="{{$fn}}" value="{{index $ctx.Values $fn}}" placeholder="{{$fn}}" style="background:#fef9c3"{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} readonly{{end}}
          title="Реквизит формы '{{$el.DataPath}}' не найден среди полей сущности"{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>
      {{end}}
    {{end}}
    {{if and $el.Hint $el.HintInline}}<small style="color:#94a3b8;font-size:11px">{{$el.Hint}}</small>{{end}}
  {{if $el.HiddenWhen}}</fieldset>{{else}}</div>{{end}}
{{else if eq (str $el.Kind) "ПолеСписка"}}
  {{/* Реквизит со списком значений (аналог 1С СписокВыбора): <select> из
       декларативных choices (ключ контекста — имя элемента). Выбор дёргает
       ПриИзменении тем же путём obFire, что enum/ссылка — обработчик в .form.os
       может подгрузить связанные данные и вернуть их в values. */}}
  {{$fn := dpField $el.DataPath}}
  {{$hChg := hasHandler $el "ПриИзменении"}}
  <div class="form-group{{if elFill $el}} ob-el-fill{{end}}{{if $el.TextBold}} ob-text-bold{{end}}" data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}}{{with elLayout $el}} style="{{.}}"{{end}}>
    <label>{{fieldTitleRU $el.TitleMap $fn}}{{if $effectiveReq}} <span style="color:#dc2626">*</span>{{end}}{{if and $el.Hint (not $el.HintInline)}} <span class="ob-hint" title="{{$el.Hint}}" aria-label="{{$el.Hint}}">ⓘ</span>{{end}}</label>
    {{if $el.ChoiceFreeInput}}
    {{/* choice_free_input: строка ввода + свой список вариантов (1С: СписокВыбора
         с РедактированиемТекста). Не <datalist>: Chrome подмешивает в него
         автозаполнение. Значение — то, что в строке: выбранный вариант или
         вписанный текст; при повторном открытии показывается как есть. */}}
    <div class="ob-free-choice" data-ob-free-choice>
      <input type="text" name="{{$fn}}" value="{{index $ctx.Values $fn}}" autocomplete="off" data-ob-free-choice-input{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} readonly{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>
      <button type="button" class="ob-free-choice-btn" tabindex="-1" aria-label="Выбрать из списка" title="Выбрать из списка"{{if $ro}} disabled{{end}}>▾</button>
      <div class="ob-free-choice-list" role="listbox" hidden>
        {{range index $ctx.ChoiceOptions $el.Name}}<div class="ob-free-choice-opt" role="option" data-value="{{.Value}}">{{.Label}}</div>{{end}}
      </div>
    </div>
    {{else}}
    <select name="{{$fn}}"{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if and $roUnlockable (hasHandler $el "НачалоВыбора")}} data-el="{{$el.Name}}" data-ob-list-choice="{{$el.Name}}"{{end}}{{if $ro}} disabled{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>
      <option value="">{{if $ro}}—{{else}}— выбрать —{{end}}</option>
      {{/* Текущее значение, которого нет среди вариантов (список строит
           НачалоВыбора, или вариант убрали), выводится выбранным: иначе форма
           отправляла пустое и запись стирала сохранённое значение. */}}
      {{range choiceOptionsWithCurrent (index $ctx.ChoiceOptions $el.Name) (index $ctx.Values $fn)}}
      <option value="{{.Value}}" {{if eq .Value (str (index $ctx.Values $fn))}}selected{{end}}>{{.Label}}</option>
      {{end}}
    </select>
    {{end}}
    {{if and $el.Hint $el.HintInline}}<small style="color:#94a3b8;font-size:11px">{{$el.Hint}}</small>{{end}}
  </div>
{{else if eq (str $el.Kind) "Флажок"}}
  {{$fn := dpField $el.DataPath}}
  {{$hChg := hasHandler $el "ПриИзменении"}}
  <div class="form-group managed-checkbox" data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}} style="display:flex;align-items:center;gap:8px;{{if and $el.Hint $el.HintInline}}flex-wrap:wrap;{{end}}{{elLayout $el}}">
    {{/* ПриИзменении у флажка работает так же, как у остальных полей: без
         data-ob-fire-change обработчик «поставил галку → выполнилось действие»
         молча не вызывался. */}}
    <input type="hidden" name="{{if $ctx.IsProcessor}}{{processorParamPresenceName $ctx.Processor $fn}}{{else}}_ob_present_{{$fn}}{{end}}" value="1" data-ob-checkbox-presence="1"{{if $ro}} disabled{{end}}>
    <input type="checkbox" id="cb-{{$fn}}" name="{{$fn}}" value="true"{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}
      {{if eq (index $ctx.Values $fn) "true"}}checked{{end}}{{if $ro}} disabled{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>
    <label for="cb-{{$fn}}" style="margin-bottom:0;cursor:pointer">{{fieldTitleRU $el.TitleMap $fn}}{{if $effectiveReq}} <span style="color:#dc2626">*</span>{{end}}{{if and $el.Hint (not $el.HintInline)}} <span class="ob-hint" title="{{$el.Hint}}" aria-label="{{$el.Hint}}">ⓘ</span>{{end}}</label>
    {{if and $el.Hint $el.HintInline}}<small style="color:#94a3b8;font-size:11px;flex-basis:100%">{{$el.Hint}}</small>{{end}}
  </div>
{{else if eq (str $el.Kind) "Надпись"}}
  <div class="form-decoration{{if $el.TextBold}} ob-text-bold{{end}}{{if elTextColor $el}} ob-text-colored{{end}}" data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}}{{elHintAttrs $ctx $el ""}} style="padding:6px 0;color:#475569;font-size:13px;{{elLayout $el}}{{elTextColor $el}}">
    {{if not $el.TitleHidden}}{{fieldTitleRU $el.TitleMap $el.Name}}{{end}}
  </div>
{{else if eq (str $el.Kind) "Кнопка"}}
  {{/* placement: header — кнопка рисуется в строке команд формы (form-header-commands), а не в теле. */}}
  {{if and (formHeaderPlaced $el) (not $.HeaderPass)}}{{else}}
  {{if savedPhoneLinkElement $ctx.Form $el}}
  {{if and (not $ro) (not $ctx.IsNew) (not $ctx.IsPopup) (not (elHidden $ctx $el))}}
  {{if $ctx.Form.SavedPhoneMatch.LinkMenu}}
  <button type="button" id="ob-saved-phone-link" class="btn ob-saved-phone-menu-button" data-ob-saved-phone-menu="{{$el.Name}}" aria-controls="ob-saved-phone-menu" popovertarget="ob-saved-phone-menu" hidden>{{fieldTitleRU $el.TitleMap $el.Name}}</button>
  <span id="ob-saved-phone-empty" class="ob-saved-phone-empty" hidden>{{t $ctx.Lang "Заявок у клиента нет"}}</span>
  <div id="ob-saved-phone-menu" class="ob-saved-phone-menu" popover="auto" aria-label="{{fieldTitleRU $el.TitleMap $el.Name}}" hidden>
    <table aria-label="{{fieldTitleRU $el.TitleMap $el.Name}}">
      <thead><tr>
        <th scope="col">{{t $ctx.Lang "Дата приёма"}}</th>
        <th scope="col">{{t $ctx.Lang "Номер"}}</th>
        <th scope="col">{{t $ctx.Lang "ФИО клиента"}}</th>
        <th scope="col">{{t $ctx.Lang "Бренд компании"}}</th>
        <th scope="col">{{t $ctx.Lang "Статус заявки"}}</th>
      </tr></thead>
      <tbody></tbody>
    </table>
  </div>
  {{else}}
  <button type="button" form="main-form" id="ob-saved-phone-link" class="ob-saved-phone-link" data-ob-saved-phone-link data-ob-fire-click="{{$el.Name}}" hidden></button>
  {{end}}
  {{end}}
  {{else}}
  {{$clickAction := or (hasHandler $el "Нажатие") (eq $el.View "grid-search") (and $ctx.IsProcessor (processorExecuteFallbackButton $ctx.Form $el))}}
  {{$canClick := and $roUnlockable (not (effectiveFormElementReadOnly $ctx.Form $el)) (not $.TableWriteDenied) $clickAction}}
  {{$hotKey := ""}}{{if $canClick}}{{$hotKey = normalizedFormHotkey $el.HotKey}}{{end}}
  {{$buttonLayout := elLayout $el}}
  {{$buttonHidden := elHidden $ctx $el}}
  {{if $buttonLayout}}<div class="managed-btn-layout" data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}} style="{{if $buttonHidden}}display:none;{{end}}{{$buttonLayout}}">{{end}}
  <button type="button" class="btn {{appFormButtonClass $el.Name (fieldTitleRU $el.TitleMap $el.Name) (formButtonPrimary $el $ctx.LegacyEntityUI) $ctx.LegacyEntityUI}} managed-btn"{{if and $buttonHidden (not $buttonLayout)}} style="display:none;{{elBackground (formButtonBackground $el $ctx.LegacyEntityUI)}}"{{else}}{{with elBackground (formButtonBackground $el $ctx.LegacyEntityUI)}} style="{{.}}"{{end}}{{end}}{{if not $buttonLayout}} data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}}{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $hotKey}} data-ob-hotkey="{{$hotKey}}" aria-keyshortcuts="{{formHotkeyARIA $hotKey}}"{{end}}{{elHintAttrs $ctx $el $hotKey}}{{if $ro}} disabled{{end}}{{if $canClick}} data-ob-fire-click="{{$el.Name}}"{{if eq $el.View "grid-search"}} data-ob-grid-search="{{$el.DataPath}}"{{end}}{{if and $el.ImageUpload $ctx.CanWrite (not $ctx.IsProcessor)}} data-ob-form-image-upload{{end}}{{if $el.SingleFlight}} data-ob-single-flight{{end}}{{if and $ctx.WorkbookPickerID $el.WorkbookSave}} data-ob-workbook-save{{with $el.WorkbookSavePicker}} data-ob-workbook-filename="{{.}}"{{end}}{{end}}{{with $el.TabularProgress}} data-ob-tabular-progress="{{.}}"{{end}}{{if $el.ButtonProgress}} data-ob-button-progress{{end}}{{with $.TableName}} data-ob-fire-tp="{{.}}"{{end}}{{end}}{{if $.HeaderPass}} form="main-form"{{end}}{{if $.TableWriteDenied}} data-ob-write-denied="1"{{end}}>
    {{fieldTitleRU $el.TitleMap $el.Name}}
  </button>
  {{if and $canClick $el.ImageUpload $ctx.CanWrite (not $ctx.IsProcessor) (not $ro)}}<input type="file" name="_ob_form_image" accept="image/jpeg,image/png" hidden data-ob-binary-file="{{$el.Name}}" data-ob-form-image-button="{{$el.Name}}">{{end}}
  {{if and $ctx.WorkbookPickerID $el.WorkbookSave}}<span data-ob-workbook-progress role="status" hidden>⌛ <span data-ob-tabular-percent>0%</span></span>{{end}}
  {{if $el.ButtonProgress}}<span role="status" hidden><span data-ob-tabular-percent></span></span><script src="/static/tabular.js"></script>{{end}}
  {{if $buttonLayout}}</div>{{end}}
  {{end}}
  {{end}}
{{else if eq (str $el.Kind) "Аудиоплеер"}}
{{if and (formHeaderPlaced $el) (not $.HeaderPass)}}{{else}}
  {{$source := audioField $el.DataPath}}{{$title := audioField $el.TitleFrom}}
  {{template "ob-audio-controls" (dict "Name" $el.Name "Lang" $ctx.Lang "SourceField" $source "TitleField" $title "Source" (audioSource $ctx $source) "Title" (or (audioValue $ctx $title) (fieldTitleRU $el.TitleMap $el.Name)) "ReadOnly" $ro "Hidden" (elHidden $ctx $el) "Path" (elPath $ctx $el) "PlayEvent" (hasHandler $el "Воспроизведение"))}}
{{end}}
{{else if eq (str $el.Kind) "ПолеКартинки"}}
  {{/* width/height здесь ограничивают САМУ картинку — так было до общего
       контракта раскладки (#1185), и менять смысл ключей значило бы перестроить
       уже написанные формы. Общим остаётся выравнивание: блок-обёртка нужна
       затем, что auto-margin на инлайновой картинке не работает. */}}
  <div class="form-picture"{{with elAlign $el}} style="{{.}}"{{end}}>
  {{if $el.Picture}}
    {{$pictureWidth := elPictureSize $el.Width}}{{$pictureHeight := elPictureSize $el.Height}}
    <img src="/static/forms/{{$el.Picture}}" alt="{{$el.Name}}" data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}} style="max-width:{{if $pictureWidth}}{{$pictureWidth}}px{{else}}100px{{end}};max-height:{{if $pictureHeight}}{{$pictureHeight}}px{{else}}100px{{end}}">
  {{else if $el.DataPath}}
    {{/* Картинка из вложения: реквизит data_path хранит идентификатор
         вложения (как фото мастера в заявке), щелчок открывает её в полном
         размере в новой вкладке — как «Поле картинки … Нажатие» 1С. Скрытое
         поле несёт значение реквизита как есть: ответ события меняет его, и
         refreshPictureBindings перерисовывает картинку. Если реквизит на
         форме редактирует другой элемент, скрытое поле не отправляется (без
         name) и берёт значение у редактора — одно значение на name. */}}
    {{$fn := dpField $el.DataPath}}{{$raw := pictureRawValue (index $ctx.Values $fn)}}{{$aid := pictureAttachmentID $raw}}
    {{$pictureWidth := elPictureSize $el.Width}}{{$pictureHeight := elPictureSize $el.Height}}
    <input type="hidden"{{if not (formFieldHasEditor $ctx.Form $fn)}} name="{{$fn}}"{{end}} value="{{$raw}}" data-ob-picture-for="{{$el.Name}}" data-ob-picture-field="{{$fn}}">
    <a data-ob-picture-link="{{$el.Name}}" href="{{if $aid}}/ui/attachments/{{$aid}}/download{{end}}" target="_blank" rel="noopener" title="{{t $ctx.Lang "Открыть в полном размере"}}"{{if not $aid}} hidden{{end}}>
      <img src="{{if $aid}}/ui/attachments/{{$aid}}/download{{end}}" alt="{{$el.Name}}" data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}} style="max-width:{{if $pictureWidth}}{{$pictureWidth}}px{{else}}100px{{end}};max-height:{{if $pictureHeight}}{{$pictureHeight}}px{{else}}100px{{end}}">
    </a>
    <span data-ob-picture-empty="{{$el.Name}}" style="color:#94a3b8"{{if $aid}} hidden{{end}}>{{t $ctx.Lang "Нет изображения"}}</span>
  {{else}}
    <span data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}} style="color:#cbd5e1">[Картинка: {{$el.Name}}]</span>
  {{end}}
  </div>
{{else if eq (str $el.Kind) "ТабличнаяЧасть"}}
  {{$tableLayout := enhancedTableLayout $el $ctx.LegacyEntityUI}}
  {{/* Табличная часть в managed-форме (план 37, этап 8). Имена name= совпадают
       с парсером parseTablePartRows: "tp.<TPName>.<idx>.<field>". obFire-JS
       перерисовывает tbody#mtp-body-<TPName> при изменении tableparts.
       Ссылочные колонки — select с TPRefOptions, иначе UUID без имени. */}}
  {{$tpName := canonicalFormTableName $ctx.Form $ctx.Entity (dpField $el.DataPath)}}
  {{$tpMeta := tablePartByName $ctx.Entity $tpName}}
  {{$tableHidden := elHiddenStyle $ctx $el}}
  {{$tpRows := index $ctx.TablePartRows $tpName}}
  {{if $tableHidden}}{{$tpRows = slice $tpRows 0 0}}{{end}}
  {{if $el.TablePayloadOnly}}
    {{if and (not $ro) $ctx.CanWrite}}
    <input type="hidden" name="tp_json.{{$tpName}}" id="tp-json-{{$tpName}}" value="{{if $tpRows}}{{jsJSON $tpRows}}{{else}}[]{{end}}">
    {{end}}
  {{else}}
  {{if $el.HiddenWhen}}<fieldset data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}} data-ob-control-fieldset="1" data-ob-hidden-table="1"{{if $tableHidden}} disabled{{end}} style="{{$tableHidden}}border:0;padding:0;margin:0;min-width:0">{{end}}
  {{$tpRef := tpChoiceRefOptions $ctx $el (index (tpNewRefOptions $ctx) $tpName)}}
  {{$tpEnum := index $ctx.TPEnumLabels $tpName}}
  {{$tpCmds := tpCommandButtons $el}}
  {{$tpHasCommands := hasTPCommands $el}}
  {{$tpReadOnly := or $ro (not $ctx.CanWrite)}}
  {{$rowActions := not $el.FixedRows}}
  {{/* data-ob-tp — граница табличной части для клиентского пересчёта условий:
       её содержимое (грид, кнопки строк, командные кнопки) applyElementStates
       не трогает. Состояние тут складывается не только из условий, но и из
       права на запись, а его в карте состояний нет — сняв запрет «заодно» с
       родительской группой, клиент включил бы добавление строк там, где сервер
       его запретил. Каскад от группы табличную часть достаёт, но на отрисовке:
       $ro уже содержит условие предка (#1184). */}}
  <div class="managed-tp{{if and (not $ctx.LegacyEntityUI) $el.Enhanced $el.Enhanced.Compact}} ob-compact-table{{end}}{{if not $ctx.LegacyEntityUI}} ob-managed-table{{end}}{{if and (not $ctx.LegacyEntityUI) $tableLayout.FitWindow}} ob-managed-table-fit{{end}}" data-ob-tp="{{$el.Name}}"{{if hasHandler $el "ПослеОткрытия"}} data-ob-after-open="{{$el.Name}}"{{end}}>
  {{if $tpMeta}}
  {{if not $el.TitleHidden}}<h3 class="ob-table-title" style="margin:18px 0 8px;font-size:14px;{{tableTitleStyle $ctx.Form}}">{{fieldTitleRU $el.TitleMap (or (tablePartTitle $tpMeta) $tpName)}}</h3>{{end}}
  {{$tpVirtualCols := managedTPVirtualColumns $tpMeta.Fields $el.VirtualColumns}}
  {{/* Состав и порядок колонок задают дети kind: Колонка (план 154). Реквизит,
       не попавший в выбор, остаётся в плане скрытым: убрать его из полезной
       нагрузки значит затереть его в базе при следующей же записи. */}}
  {{$tpPlan := managedTPColumnsHiddenWhen (managedTPColumnsTitled (managedTPColumnPlan $el $tpMeta.Fields) $ctx.Values) $ctx}}
  {{$tpColEvents := managedTPColumnEventsJSON $tpPlan $tpReadOnly}}
  {{if $tpCmds}}
  <div style="display:flex;gap:6px;flex-wrap:wrap;margin-bottom:6px">
    {{range $tpCmds}}
    {{$cmdRO := or $tpReadOnly (effectiveFormElementReadOnly $ctx.Form .)}}
    {{$clickAction := hasHandler . "Нажатие"}}
    {{$hotKey := ""}}{{if and (not $cmdRO) $clickAction}}{{$hotKey = normalizedFormHotkey .HotKey}}{{end}}
    <button type="button" class="btn btn-sm" style="background:#eef2ff;color:#3730a3;border:1px solid #c7d2fe;{{elLayout .}}"
      {{if .AccessKey}}accesskey="{{.AccessKey}}" {{end}}{{if $hotKey}}data-ob-hotkey="{{$hotKey}}" aria-keyshortcuts="{{formHotkeyARIA $hotKey}}" title="{{$hotKey}}" {{end}}{{if $cmdRO}}disabled{{end}}{{if and (not $cmdRO) $clickAction}} data-ob-fire-click="{{.Name}}" data-ob-fire-tp="{{$tpName}}"{{if .TableCurrentRow}} data-ob-table-current-row{{end}}{{end}}>
      {{fieldTitleRU .TitleMap .Name}}
    </button>
    {{end}}
  </div>
  {{end}}
  {{if not $el.NoGrid}}
  {{/* Высота сетки по умолчанию считается по числу строк; ключ height (#1185)
       её перебивает — «покажи 15 строк» иначе задать нечем. */}}
  {{if not $tpReadOnly}}<div class="ob-grid-validation" role="alert" data-ob-grid-validation="{{t (str $ctx.Lang) "Строка {row}, «{column}». Значение не выбрано из списка."}}" hidden></div>{{end}}
  <div id="sg-{{$tpName}}" class="ob-grid{{tableHeaderClass $el}}" style="{{tpGridCSS $tableLayout (len $tpRows)}}{{tableHeaderVars $el}}"
       data-sg-tp="{{$tpName}}"
       data-sg-el="{{$el.Name}}"{{if and $el.GridAddOnEmptyClick $rowActions (not $tpReadOnly) (not $el.GridPickRowsOnly)}} data-sg-add-on-empty-click="1"{{end}}{{if $el.HideTotals}} data-sg-hide-totals="1"{{end}}{{if and (not $ctx.LegacyEntityUI) $el.GridRowHeight}} data-sg-row-height="{{$el.GridRowHeight}}"{{end}}{{if $el.RowNumbers}} data-sg-row-numbers="1"{{end}}{{if $el.WrapHeaders}} data-sg-wrap-headers="1"{{end}}{{with $el.TotalsCaption}} data-sg-totals-caption="{{.}}"{{end}}{{if $tableLayout.FitWindow}}
       data-ob-fit-grid="1"{{end}}
       data-sg-path="{{elPath $ctx $el}}"
       {{with gridLayoutAttr $ctx $el.Name}}data-sg-layout="{{.}}"{{end}}
       {{with gridOrderAttr $ctx $el.Name}}data-sg-order="{{.}}"{{end}}
       {{with gridWidthsAttr $ctx $el.Name}}data-sg-widths="{{.}}"{{end}}
       {{if $tpReadOnly}}data-sg-ro="1"{{end}}
       {{if $el.FixedRows}}data-sg-fixed-rows="1"{{end}}{{if $el.GridFitColumns}} data-sg-fit-columns="1"{{end}}{{if $el.GridPickRowsOnly}} data-sg-pick-rows-only="1"{{end}}
       {{if and (not $tpReadOnly) (hasHandler $el "ПриИзменении")}}data-sg-recalc="1"{{end}}
       {{if $el.AutoSum}}data-sg-autosum="1"{{end}}
	   {{if and $rowActions (not $tpReadOnly) (hasHandler $el "ПриДобавленииСтроки")}}data-sg-rowadd="1"{{end}}
	   {{if and $rowActions (not $tpReadOnly) (hasHandler $el "ПриУдаленииСтроки")}}data-sg-rowdel="1"{{end}}
	   {{if and (not $tpReadOnly) (hasHandler $el "ПриАктивизацииСтроки")}}data-sg-rowactivate="1"{{end}}
	   {{if and (not $tpReadOnly) (hasHandler $el "ПриИзмененииСтроки")}}data-sg-rowchange="1"{{end}}
	   {{if and $rowActions (not $tpReadOnly) (hasHandler $el "ПослеДобавленияСтроки")}}data-sg-rowafteradd="1"{{end}}
       {{/* id — имя реквизита (по нему идёт привязка данных и разбор tp.*),
            name — только подпись колонки: синоним реквизита, как в автоформе. */}}
       {{if $tpColEvents}}data-sg-colevents="{{$tpColEvents}}"{{end}}
       {{if not $tpReadOnly}}{{with $el.GridEditNext}}data-sg-edit-next='{{jsJSON .}}'{{end}}{{end}}
       {{if and (not $tpReadOnly) $el.GridRestoreInvalidReference}}data-sg-restore-invalid-ref="1"{{end}}
       data-sg-cols='{{managedTPColumnsJSON $ctx $tpPlan $tpVirtualCols $el $tpReadOnly (str $ctx.Lang) $ctx.RefWriteAccess $tpName $ctx.RefFilter}}'
       data-sg-ref='{{if $tableHidden}}{}{{else}}{{jsJSON (tpGridLabels $ctx $tpName $tpRef)}}{{end}}'
       data-sg-choices='{{if $tableHidden}}{}{{else}}{{jsJSON $tpRef}}{{end}}'
       data-sg-choice='{{jsJSON (tpChoiceContexts $ctx $el)}}'
       data-sg-choice-rows='{{if $tableHidden}}{}{{else}}{{jsJSON (tpChoiceRows $ctx $el)}}{{end}}'
       data-sg-enum='{{jsJSON $tpEnum}}'
       data-sg-rows='{{managedTPRowsJSON $tpMeta.Fields $tpRows}}'
       {{if $tpHasCommands}}data-sg-cmd="1"{{end}}
       {{if and $rowActions (not $tpReadOnly)}}title="{{if not $el.GridPickRowsOnly}}Insert; F9; {{end}}Delete; Ctrl+↑/↓" aria-keyshortcuts="{{if not $el.GridPickRowsOnly}}Insert F9 {{end}}Delete Control+ArrowUp Control+ArrowDown"{{end}}></div>
  {{if not $tpReadOnly}}<input type="hidden" name="tp_json.{{$tpName}}" id="tp-json-{{$tpName}}" value="">{{end}}
  <div{{if not $ctx.LegacyEntityUI}} class="ob-table-row-toolbar"{{end}} style="display:flex;gap:6px;margin-top:4px">
    {{/* У таблицы «только показать» (результаты поиска, итоги) кнопок правки
         строк нет вовсе: раньше они рисовались серыми и занимали место,
         обещая действие, которого нет. Такая таблица — закрытая целиком или
         со всеми видимыми колонками readonly; второе важно там, где нужен
         щелчок по строке: саму таблицу закрывать нельзя. */}}
    {{if and $rowActions (not $tpReadOnly) (managedTPEditable $tpPlan)}}
    {{if not $el.GridPickRowsOnly}}<button type="button" class="btn btn-sm" style="background:#e2e8f0;color:#475569"
      data-ob-grid-add="{{$tpName}}" title="Insert" aria-keyshortcuts="Insert">+ Добавить строку</button>{{end}}
    <button type="button" class="btn btn-sm" style="background:#fee2e2;color:#991b1b"
      data-ob-grid-del="{{$tpName}}" title="Delete" aria-keyshortcuts="Delete">− Удалить строку</button>
    {{end}}
    {{/* display:none, а не hidden: display у .btn перебивает атрибут hidden. */}}
    {{if gridLayoutAttr $ctx $el.Name}}<button type="button" class="btn btn-sm" style="margin-left:auto;background:#f1f5f9;color:#64748b{{if not (or (gridOrderAttr $ctx $el.Name) (gridWidthsAttr $ctx $el.Name))}};display:none{{end}}"
      data-ob-grid-order-reset="{{$tpName}}"
      title="{{t $ctx.Lang "Колонки можно переставлять, перетаскивая заголовок, и менять ширину, перетаскивая его границу"}}">{{t $ctx.Lang "Стандартные колонки"}}</button>{{end}}
  </div>
{{else}}
{{/* Маркер присутствия простой таблицы: строки — это ключи tp.X.<i>.<колонка>,
     и удалив их все, браузер шлёт то же самое, что и форма, где таблицы вовсе
     не было (скрыта hidden_when). Различает эти случаи только маркер. */}}
{{if not $tpReadOnly}}<input type="hidden" name="tp_present.{{$tpName}}" value="1">{{end}}
{{$capped := and (not $ctx.LegacyEntityUI) (gt $el.MaxHeight 0)}}
{{$deleteCol := and $rowActions (or $ctx.LegacyEntityUI (not $tpReadOnly))}}
{{$visibleRows := 0}}{{if and (not $ctx.LegacyEntityUI) $el.Enhanced (gt $el.Enhanced.Rows 0) (not $tableLayout.FitWindow)}}{{$visibleRows = managedVTVisibleRows $tableLayout}}{{end}}
{{if or $ctx.ObjectFormLayout (not $ctx.LegacyEntityUI)}}<div class="ob-object-table-scroll{{if not $ctx.LegacyEntityUI}} ob-table-rows{{end}}"{{if and (not $ctx.LegacyEntityUI) $tableLayout.FitWindow}} data-ob-fit-grid="1"{{end}}{{if gt $visibleRows 0}} data-ob-tp-visible-rows="{{$visibleRows}}"{{end}}{{if and (not $ctx.LegacyEntityUI) (or $capped (gt $tableLayout.Height 0) (gt $visibleRows 0))}} style="{{if gt $visibleRows 0}}height:{{managedVTRowsHeight $visibleRows}}px;{{else if gt $tableLayout.Height 0}}height:{{$tableLayout.Height}}px;{{end}}{{if $capped}}max-height:{{$el.MaxHeight}}px;min-height:0;{{end}}overflow:auto"{{end}}>{{end}}
<table class="tp-table{{tableHeaderClass $el}}" data-tp="{{$tpName}}" data-ob-dom-table="{{$tpName}}"{{if and $rowActions (not $deleteCol)}} data-ob-no-delete-col{{end}}{{if $el.FixedRows}} data-ob-fixed-rows="1"{{end}} data-ob-readonly="{{if $tpReadOnly}}1{{else}}0{{end}}"{{$thLay := elLayout $el}}{{$thVars := tableHeaderVars $el}}{{if or $thLay $thVars $capped}} style="{{$thLay}}{{$thVars}}{{if $capped}}max-width:100%;{{end}}"{{end}}
  data-ob-element="{{$el.Name}}"{{if and $rowActions (not $tpReadOnly) (hasHandler $el "ПриДобавленииСтроки")}} data-ob-rowadd="1"{{end}}{{if and $rowActions (not $tpReadOnly) (hasHandler $el "ПриУдаленииСтроки")}} data-ob-rowdel="1"{{end}}
  {{if and $rowActions (not $tpReadOnly)}}title="Insert; F9; Delete; Ctrl+↑/↓" aria-keyshortcuts="Insert F9 Delete Control+ArrowUp Control+ArrowDown"{{end}}>
    <thead>
      <tr>
        {{if $tpHasCommands}}<th style="width:30px"></th>{{end}}
        {{range $c := $tpPlan}}<th{{with $c.ElPath}} data-ob-tp-col="{{.}}" data-ob-tp-col-field="{{$c.Field.Name}}"{{end}}{{if or $c.Hidden $c.CondHidden $c.Width}} style="{{if or $c.Hidden $c.CondHidden}}display:none;{{end}}{{if $c.Width}}width:{{$c.Width}}px;{{end}}"{{end}}>{{$c.Field.DisplayName (str $ctx.Lang)}}</th>{{end}}
        {{range $tpVirtualCols}}<th>{{.ColumnTitle (str $ctx.Lang)}}</th>{{end}}
        {{if $deleteCol}}<th{{if not $ctx.LegacyEntityUI}} data-ob-row-delete-col{{end}} style="width:40px"></th>{{end}}
      </tr>
    </thead>
    <tbody id="tp-body-{{$tpName}}" {{if $ctx.HideRefCard}}data-tp-hide-ref-card="1" {{end}}{{if $tpHasCommands}}data-tp-cmd="1" {{end}}{{if $tpReadOnly}}data-ob-table-readonly="1" {{end}}data-tp-choice="{{jsJSON (tpChoiceContexts $ctx $el)}}" data-tp-ref-options="{{jsJSON (tpChoiceRefOverrides $ctx $el)}}" data-tp-ref-marked="{{jsJSON (managedTPMarked $tpPlan)}}" data-tp-fields="{{managedTPFieldsAttr $tpPlan}}" data-tp-hidden-cols="{{managedTPHiddenColsJSON $tpPlan}}" data-tp-virtual-cols="{{managedTPVirtualNamesJSON $tpVirtualCols}}">
    {{range $i, $row := $tpRows}}
      <tr{{with formRowClass $row}} class="{{.}}"{{end}} tabindex="-1" aria-selected="false">
        {{if $tpHasCommands}}<td style="text-align:center"><input type="checkbox" class="_tp-sel"{{if $tpReadOnly}} disabled{{end}}></td>{{end}}
        {{range $c := $tpPlan}}
        {{$f := $c.Field}}
        <td{{with formCellClass $row $f.Name}} class="{{.}}"{{end}}{{if or $c.Hidden $c.CondHidden}} style="display:none"{{end}}>
          {{$v := index $row $f.Name}}
          {{if isRef (str $f.Type)}}
            <div style="display:flex;gap:4px;align-items:center">
              <select name="tp.{{$tpName}}.{{$i}}.{{$f.Name}}" style="flex:1" data-ref-entity="{{$f.RefEntity}}"{{refPickAttrs false $f.ChoiceShowDeleted}}{{with index (tpChoiceContexts $ctx $el) $f.Name}} data-ref-choice-context="{{.}}" data-ref-row-id="{{$i}}"{{end}}{{if $ctx.RefFilter}}{{with index $ctx.RefFilter (printf "%s.%s" $tpName $f.Name)}} data-ref-filter="{{.}}"{{end}}{{end}}{{if and ($f.InlineCreateEnabled true) (refWriteAllowed $ctx.RefWriteAccess $f.RefEntity)}} data-ref-allow-create="1"{{end}}{{if $tpReadOnly}} disabled{{end}}>
                <option value="">{{if $tpReadOnly}}—{{else}}— выбрать —{{end}}</option>
                {{range tpChoiceOptions $ctx $el $f.Name $i $tpRef $tpName (refID $v)}}
                <option value="{{index . "id"}}"{{refOptionStyle .}} {{if eq (str (index . "id")) (refID $v)}}selected{{else}}{{refOptionDisabled .}}{{end}}{{if index . "_choice_outside_filter"}} data-ob-choice-outside-filter="1"{{end}}>{{index . "_label"}}</option>
                {{end}}
              </select>
              <button type="button" data-ob-ref-picker="closest"{{if $tpReadOnly}} disabled{{end}} style="padding:4px 8px;border:1px solid #e2e8f0;border-radius:5px;background:#f8fafc;cursor:pointer;font-size:12px;flex-shrink:0" title="Выбрать из списка">...</button>
              {{if not $ctx.HideRefCard}}<button type="button" data-ob-ref-current="closest" data-ob-readonly-navigation="1" style="padding:4px 7px;border:1px solid #e2e8f0;border-radius:5px;background:#f8fafc;cursor:pointer;font-size:12px;flex-shrink:0" title="Открыть карточку">🔍</button>{{end}}
            </div>
          {{else if eq (str $f.Type) "number"}}
            <input type="number" step="any" name="tp.{{$tpName}}.{{$i}}.{{$f.Name}}" value="{{$v}}" data-tp-num="{{$f.Name}}"{{if $tpReadOnly}} disabled{{else}} data-ob-recalc-tp-row{{end}}>
          {{else if isEnum (str $f.Type)}}
            {{/* Список значений перечисления, как в автоформе (#1010). Перерисовка
                 таблицы после события формы (applyTableParts) рисовала <select>
                 уже давно — а первичный рендер оставался текстовым полем, и
                 набранное руками значение доезжало до записи. */}}
            <select name="tp.{{$tpName}}.{{$i}}.{{$f.Name}}"{{if $tpReadOnly}} disabled{{end}}>
              <option value="">{{if $tpReadOnly}}—{{else}}— выбрать —{{end}}</option>
              {{range tpEnumOptions $ctx.TPEnumLabels $ctx.TPEnumOrder $tpName $f.Name $v}}
              <option value="{{.Value}}"{{if .Selected}} selected{{end}}{{if .Unknown}} style="color:#dc2626"{{end}}>{{if .Unknown}}⚠ {{end}}{{.Label}}</option>
              {{end}}
            </select>
          {{else if eq (str $f.Type) "date"}}
            {{/* Дата: в текстовом поле простая таблица показывала сырое
                 «2026-10-19T09:15:30». Только для чтения — текст, как у даты
                 в сетке и в списке («19.10.2026 09:15:30»: поле даты браузер
                 показал бы с запятой и календарём); иначе — поле даты, как в
                 шапке, шаг в секунду — правка строки не отрежет секунды. */}}
            {{if $tpReadOnly}}<input type="text" name="tp.{{$tpName}}.{{$i}}.{{$f.Name}}" value="{{fmtDate $v}}" disabled data-ob-date-text>{{else}}<input type="datetime-local" step="1" name="tp.{{$tpName}}.{{$i}}.{{$f.Name}}" value="{{tpDateInput $v}}" data-ob-recalc-tp-row>{{end}}
          {{else if eq (str $f.Type) "bool"}}
            <input type="checkbox" class="ob-tp-bool" name="tp.{{$tpName}}.{{$i}}.{{$f.Name}}" value="true"{{if checked $v}} checked{{end}}{{if $tpReadOnly}} disabled{{end}}>{{template "tp-bool-text"}}
          {{else}}
            <input type="text" name="tp.{{$tpName}}.{{$i}}.{{$f.Name}}" value="{{$v}}"{{if $tpReadOnly}} disabled{{else}} data-ob-recalc-tp-row{{end}}>
          {{end}}
        </td>
        {{end}}
        {{/* Виртуальная колонка — только текст: значение не хранится, и поля
             ввода у неё быть не должно, иначе правка выглядела бы сохраняемой. */}}
        {{range $vc := $tpVirtualCols}}<td data-ob-virtual-col="{{$vc.Name}}"{{with formCellClass $row $vc.Name}} class="{{.}}"{{end}}>{{displayValue (index $row $vc.Name)}}</td>{{end}}
        {{if $deleteCol}}<td><button type="button" class="del-btn"{{if $tpReadOnly}} disabled{{else}} data-ob-remove-row title="Delete" aria-keyshortcuts="Delete"{{end}}>×</button></td>{{end}}
      </tr>
    {{end}}
    </tbody>
    {{if not $el.HideTotals}}<tfoot id="tp-foot-{{$tpName}}" class="tp-footer" style="display:none"><tr>
      {{if $tpHasCommands}}<td></td>{{end}}
      {{range $c := $tpPlan}}{{$f := $c.Field}}{{if $c.Hidden}}<td style="display:none"></td>{{else if eq (str $f.Type) "number"}}<td class="tp-total" data-tp-total="{{$tpName}}.{{$f.Name}}" style="{{if $c.CondHidden}}display:none;{{end}}text-align:right;font-variant-numeric:tabular-nums">0</td>{{else}}<td{{if $c.CondHidden}} style="display:none"{{end}}></td>{{end}}{{end}}{{range $tpVirtualCols}}<td></td>{{end}}{{if $deleteCol}}<td{{if not $ctx.LegacyEntityUI}} data-ob-row-delete-col{{end}}></td>{{end}}
    </tr></tfoot>{{end}}
  </table>
{{if or $ctx.ObjectFormLayout (not $ctx.LegacyEntityUI)}}</div>{{end}}
  {{if and $rowActions (or $ctx.LegacyEntityUI (not $tpReadOnly))}}
  <button type="button" class="btn btn-sm{{if not $ctx.LegacyEntityUI}} ob-table-row-toolbar{{end}}" style="background:#e2e8f0;color:#475569;margin:0 0 12px"{{if $tpReadOnly}} disabled{{else}}
    data-ob-add-tp="{{$tpName}}" data-ob-element="{{$el.Name}}" title="Insert" aria-keyshortcuts="Insert"{{end}}>
    + Добавить строку
  </button>
  {{end}}
{{end}}
  {{else}}
  {{/* ValueTable: формовый атрибут-таблица (не документная ТЧ). */}}
  {{$vtCols := formAttrVT $ctx.Form $tpName}}
  {{if $vtCols}}
  {{$vtRows := index $ctx.TablePartRows $tpName}}
  {{if $tableHidden}}{{$vtRows = slice $vtRows 0 0}}{{end}}
  {{$vtCmds := tpCommandButtons $el}}
  {{$vtLayout := elLayout $tableLayout}}
  {{$vtWidthKey := ""}}{{if $el.ResizeColumns}}{{$vtWidthKey = gridLayoutAttr $ctx $el.Name}}{{end}}
  {{/* Заданная высота ограничивает весь блок ValueTable, включая строки и команды. */}}
  {{if or $vtLayout $vtWidthKey}}<div class="managed-vt-layout{{if $vtWidthKey}} ob-vt-resize-layout{{end}}{{if and (elFill $tableLayout) $ctx.LegacyEntityUI}} managed-vt-scroll{{end}}{{if not $ctx.LegacyEntityUI}} ob-managed-vt{{end}}" data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}} style="{{$vtLayout}}">{{end}}
  {{/* Заголовок ValueTable находится в том же контейнере высоты, что и таблица. */}}
  {{/* show_count — число записей в заголовке: «Заявки клиента (5)»; после событий
       формы его обновляет перерисовка таблицы (applyFormTables). */}}
  {{if not $el.TitleHidden}}<h3 class="ob-table-title" style="font-size:14px;font-weight:600;margin:0 0 8px;{{tableTitleStyle $ctx.Form}}">{{fieldTitleRU $el.TitleMap $tpName}}{{if $el.ShowCount}} <span data-ob-vt-count="{{$tpName}}">({{len $vtRows}})</span>{{end}}</h3>{{end}}
  {{$vtPlan := managedVTColumnsHiddenWhen (managedVTColumnPlan $el $vtCols) $ctx}}
  {{$vtEditable := and $rowActions (managedVTEditable $vtPlan)}}
  {{$vtDeleteCol := and $vtEditable (or $ctx.LegacyEntityUI (not $tpReadOnly))}}
  {{$vtActivate := hasHandler $el "ПриАктивизацииСтроки"}}
  {{$vtChange := hasHandler $el "ПриИзмененииСтроки"}}
  {{if $vtCmds}}
  <div style="display:flex;gap:6px;flex-wrap:wrap;margin-bottom:6px">
    {{range $vtCmds}}
    {{$cmdRO := or $tpReadOnly (effectiveFormElementReadOnly $ctx.Form .)}}
    {{$clickAction := hasHandler . "Нажатие"}}
    {{$hotKey := ""}}{{if and (not $cmdRO) $clickAction}}{{$hotKey = normalizedFormHotkey .HotKey}}{{end}}
    <button type="button" class="btn btn-sm" style="background:#eef2ff;color:#3730a3;border:1px solid #c7d2fe;{{elLayout .}}"
      {{if .AccessKey}}accesskey="{{.AccessKey}}" {{end}}{{if $hotKey}}data-ob-hotkey="{{$hotKey}}" aria-keyshortcuts="{{formHotkeyARIA $hotKey}}" title="{{$hotKey}}" {{end}}{{if $cmdRO}}disabled{{else if $clickAction}}data-ob-fire-click="{{.Name}}" data-ob-fire-tp="{{$tpName}}"{{end}}>
      {{fieldTitleRU .TitleMap .Name}}
    </button>
    {{end}}
  </div>
  {{end}}
  {{/* rows — ровно столько видимых строк: шапка закреплена, остальное
       прокручивается внутри, высота блока не зависит от числа записей (пустая
       таблица той же высоты). Высоту по реальным строкам досчитывает клиент
       (obFitVtRows), здесь — оценка, чтобы форма не прыгала при загрузке. */}}
  {{if $vtWidthKey}}<button type="button" class="btn btn-sm ob-vt-width-reset" data-ob-vt-width-reset hidden>{{t $ctx.Lang "Стандартные колонки"}}</button>{{end}}
  {{$vtRowsN := managedVTVisibleRows $el}}
  {{if and (not $ctx.LegacyEntityUI) $tableLayout.FitWindow}}{{$vtRowsN = 0}}{{end}}
  {{if or $vtRowsN (not $ctx.LegacyEntityUI) $vtWidthKey}}<div class="{{if $vtWidthKey}}ob-vt-resize-scroll {{end}}{{if $vtRowsN}}managed-vt-rows{{end}}{{if not $ctx.LegacyEntityUI}} ob-table-rows ob-object-table-scroll{{end}}"{{if $vtRowsN}} data-ob-vt-rows="{{$vtRowsN}}" style="height:{{managedVTRowsHeight $vtRowsN}}px"{{else if and (not $ctx.LegacyEntityUI) $tableLayout.FitWindow}} data-ob-fit-grid="1"{{end}}>{{end}}
  <table class="tp-table{{tableHeaderClass $el}}" data-vt="{{$tpName}}"{{if $vtWidthKey}} data-ob-vt-layout="{{$vtWidthKey}}"{{with gridWidthsAttr $ctx $el.Name}} data-ob-vt-widths="{{.}}"{{end}}{{end}}{{if $el.FixedRows}} data-ob-fixed-rows="1"{{end}}{{with tableHeaderVars $el}} style="{{.}}"{{end}}>
    <thead>
      <tr>
        {{range $vtPlan}}{{if not .Hidden}}<th{{if $vtWidthKey}} data-ob-vt-width-field="{{.Column.Name}}"{{end}}{{with .ElPath}} data-ob-vt-col="{{.}}"{{end}}{{with .HeaderStyle}} style="{{.}}"{{end}}>{{.Title}}</th>{{end}}{{end}}
        {{if $vtDeleteCol}}<th{{if not $ctx.LegacyEntityUI}} data-ob-row-delete-col{{end}} style="width:40px"></th>{{end}}
      </tr>
    </thead>
    <tbody id="vt-body-{{$tpName}}" {{if $tpReadOnly}}data-ob-table-readonly="1" {{end}}{{if $vtActivate}}data-ob-vt-activate="{{$el.Name}}" {{end}}{{if $vtChange}}data-ob-vt-rowchange="{{$el.Name}}" {{with $el.RowKey}}data-ob-vt-row-key="{{.}}" {{end}}{{end}}{{if or $vtActivate $vtChange}}data-ob-vt-name="{{$tpName}}" {{end}}data-vt-editable="{{if $vtDeleteCol}}1{{else}}0{{end}}"{{with $el.EmptyText}} data-vt-empty="{{.}}"{{end}} data-vt-flags="{{range $i, $col := $vtPlan}}{{if $i}},{{end}}{{$col.Column.Name}}:{{if $col.ReadOnly}}r{{end}}{{if or $col.Hidden $col.CondHidden}}h{{end}}{{end}}"{{with managedVTCondAttr $vtPlan}} data-vt-cond="{{.}}"{{end}} data-vt-fields="{{range $i, $col := $vtPlan}}{{if $i}},{{end}}{{$col.Column.Name}}|{{$col.Column.TypeRef}}{{end}}">
    {{range $i, $row := $vtRows}}
      <tr{{with formRowClass $row}} class="{{.}}"{{end}}{{if $vtActivate}} data-ob-vt-row="{{$i}}" style="cursor:pointer"{{end}}>
        {{range $col := $vtPlan}}{{$c := $col.Column}}
        {{$cellRO := or $tpReadOnly $col.ReadOnly}}
        <td{{with formCellClass $row $c.Name}} class="{{.}}"{{end}}{{if or $col.Hidden $col.CondHidden}} style="display:none"{{end}}>
          {{$v := index $row $c.Name}}
          {{if eq (lower $c.TypeRef) "number"}}
            <input type="number" step="any" name="vt.{{$tpName}}.{{$i}}.{{$c.Name}}" value="{{$v}}" data-vt-num="{{$c.Name}}"{{if $tpReadOnly}} disabled{{else if $col.ReadOnly}} readonly{{end}}>
          {{else if eq (lower $c.TypeRef) "bool"}}
            <input type="checkbox" class="ob-tp-bool" name="vt.{{$tpName}}.{{$i}}.{{$c.Name}}" value="true" {{if eq (str $v) "true"}}checked{{end}}{{if $cellRO}} disabled{{end}}>{{template "tp-bool-text"}}
            {{if and $col.ReadOnly (not $tpReadOnly)}}<input type="hidden" name="vt.{{$tpName}}.{{$i}}.{{$c.Name}}" value="{{if eq (str $v) "true"}}true{{else}}false{{end}}">{{end}}
          {{else}}
            <input type="text" name="vt.{{$tpName}}.{{$i}}.{{$c.Name}}" value="{{$v}}"{{if $tpReadOnly}} disabled{{else if $col.ReadOnly}} readonly title="{{$v}}"{{end}}>
          {{end}}
        </td>
        {{end}}
        {{if $vtDeleteCol}}<td><button type="button" class="del-btn"{{if $tpReadOnly}} disabled{{else}} data-ob-remove-row{{end}}>×</button></td>{{end}}
      </tr>
    {{end}}
    {{if and (not $vtRows) $el.EmptyText}}<tr class="ob-vt-empty"><td colspan="{{managedVTVisibleCount $vtPlan (and $vtDeleteCol (eq $ctx.LegacyEntityUI true))}}">{{$el.EmptyText}}</td></tr>{{end}}
    </tbody>
  </table>
  {{if or $vtRowsN (not $ctx.LegacyEntityUI) $vtWidthKey}}</div>{{end}}
  {{if $vtEditable}}
  <button type="button" class="btn btn-sm{{if not $ctx.LegacyEntityUI}} ob-table-row-toolbar{{end}}" style="background:#e2e8f0;color:#475569;margin:0 0 12px"{{if $tpReadOnly}} disabled{{else}}
    data-ob-add-vt="{{$tpName}}"{{end}}>
    + Добавить строку
  </button>
  {{end}}
  {{if or $vtLayout $vtWidthKey}}</div>{{end}}
  {{else}}
  <div style="background:#fef9c3;padding:8px;border-radius:6px;font-size:12px;color:#92400e">
    Табличная часть «{{$tpName}}» не найдена в метаданных сущности.
  </div>
  {{end}}
  {{end}}
  </div>
  {{if $el.HiddenWhen}}</fieldset>{{end}}
  {{end}}
{{else if eq (str $el.Kind) "ПолеДаты"}}
  {{/* Нативный выбор ДАТЫ без времени (issue #150). Браузер показывает дату
       по локали (в ru — дд.ММ.гггг). Значение круглим до YYYY-MM-DD, что
       корректно парсится при сохранении (formToFields, layout 2006-01-02). */}}
  {{$fn := dpField $el.DataPath}}
  {{$hChg := hasHandler $el "ПриИзменении"}}
  {{$dv := index $ctx.Values $fn}}
  {{if $el.HiddenWhen}}<fieldset class="form-group ob-managed-control{{if elFill $el}} ob-el-fill{{end}}{{if $el.TextBold}} ob-text-bold{{end}}{{if elTextColor $el}} ob-text-colored{{end}}" data-ob-el="{{$el.Name}}" data-ob-control-fieldset="1"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}}{{if elHiddenStyle $ctx $el}} disabled{{end}}{{with cssJoin (elLayoutEx $ctx $el) (elTextColor $el)}} style="{{.}}"{{end}}>{{else}}<div class="form-group{{if elFill $el}} ob-el-fill{{end}}{{if $el.TextBold}} ob-text-bold{{end}}{{if elTextColor $el}} ob-text-colored{{end}}" data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}}{{with cssJoin (elLayout $el) (elTextColor $el)}} style="{{.}}"{{end}}>{{end}}
    <label>{{fieldTitleRU $el.TitleMap $fn}}{{if $effectiveReq}} <span style="color:#dc2626">*</span>{{end}}{{if and $el.Hint (not $el.HintInline)}} <span class="ob-hint" title="{{$el.Hint}}" aria-label="{{$el.Hint}}">ⓘ</span>{{end}}</label>
    <input type="date" name="{{$fn}}" value="{{if ge (len $dv) 10}}{{slice $dv 0 10}}{{else}}{{$dv}}{{end}}"{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} readonly{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>
    {{if and $el.Hint $el.HintInline}}<small style="color:#94a3b8;font-size:11px">{{$el.Hint}}</small>{{end}}
  {{if $el.HiddenWhen}}</fieldset>{{else}}</div>{{end}}
{{else if eq (str $el.Kind) "Переключатель"}}
  {{/* Поле с набором значений: радио-переключатель (по умолчанию) или список
       (view: select). Для enum-поля значения берутся из перечисления
       автоматически; иначе — из el.Options. Submit шлёт обычную пару name=поле,
       значение приводится по типу поля в formToFields (план 71b, C1/C2). */}}
  {{$fn := dpField $el.DataPath}}
  {{$f := fieldByName $ctx.Entity $fn}}
  {{$cur := index $ctx.Values $fn}}
  {{$hChg := hasHandler $el "ПриИзменении"}}
  {{$enum := and $f (isEnum (str $f.Type))}}
  {{/* Радиокнопки с одним name — одна группа на всю форму, и браузер оставляет
       отмеченной последнюю из отмеченных в разметке. Копия, скрытая при
       отрисовке, поэтому кнопку не отмечает: иначе она снимала бы отметку с
       видимой копии того же реквизита. Значение ей приходит из ответа
       события, который её показывает (applyValues, #1759). */}}
  {{$radioMark := not (elHiddenStyle $ctx $el)}}
  {{if $el.HiddenWhen}}<fieldset class="form-group ob-managed-control{{if elFill $el}} ob-el-fill{{end}}{{if $el.TextBold}} ob-text-bold{{end}}{{if elTextColor $el}} ob-text-colored{{end}}" data-ob-el="{{$el.Name}}" data-ob-control-fieldset="1"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}}{{if elHiddenStyle $ctx $el}} disabled{{end}}{{with cssJoin (elLayoutEx $ctx $el) (elTextColor $el)}} style="{{.}}"{{end}}>{{else}}<div class="form-group{{if elFill $el}} ob-el-fill{{end}}{{if $el.TextBold}} ob-text-bold{{end}}{{if elTextColor $el}} ob-text-colored{{end}}" data-ob-el="{{$el.Name}}"{{with elPath $ctx $el}} data-ob-el-path="{{.}}"{{end}}{{with cssJoin (elLayout $el) (elTextColor $el)}} style="{{.}}"{{end}}>{{end}}
    <label>{{fieldTitleRU $el.TitleMap $fn}}{{if $effectiveReq}} <span style="color:#dc2626">*</span>{{end}}{{if and $el.Hint (not $el.HintInline)}} <span class="ob-hint" title="{{$el.Hint}}" aria-label="{{$el.Hint}}">ⓘ</span>{{end}}</label>
    {{if eq $el.View "select"}}
      <select name="{{$fn}}"{{if and $req (not $ro)}} required{{end}}{{if $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if $ro}} disabled{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}>
        <option value="">{{if $ro}}—{{else}}— выбрать —{{end}}</option>
        {{if $enum}}
          {{range index $ctx.EnumOptions $fn}}<option value="{{.Value}}" {{if eq .Value $cur}}selected{{end}}>{{.Label}}</option>{{end}}
        {{else}}
          {{range $el.Options}}<option value="{{.ValueStr}}" {{if eq .ValueStr $cur}}selected{{end}}>{{.Label}}</option>{{end}}
        {{end}}
      </select>
    {{else}}
      <div class="switch-options" style="display:flex;flex-wrap:wrap;gap:12px;padding:4px 0">
        {{if $enum}}
          {{range $i, $opt := index $ctx.EnumOptions $fn}}<label style="display:inline-flex;align-items:center;gap:5px;cursor:pointer"><input type="radio" name="{{$fn}}" value="{{$opt.Value}}"{{if and $req (not $ro)}} required{{end}}{{if and (eq $i 0) $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if and $radioMark (eq $opt.Value $cur)}} checked{{end}}{{if $ro}} disabled{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}> {{$opt.Label}}</label>{{end}}
        {{else}}
          {{range $i, $opt := $el.Options}}<label style="display:inline-flex;align-items:center;gap:5px;cursor:pointer"><input type="radio" name="{{$fn}}" value="{{$opt.ValueStr}}"{{if and $req (not $ro)}} required{{end}}{{if and (eq $i 0) $el.AccessKey}} accesskey="{{$el.AccessKey}}"{{end}}{{if and $radioMark (eq $opt.ValueStr $cur)}} checked{{end}}{{if $ro}} disabled{{end}}{{if and $roUnlockable $hChg}} data-ob-fire-change="{{$el.Name}}"{{end}}> {{$opt.Label}}</label>{{end}}
        {{end}}
      </div>
    {{end}}
    {{if and $el.Hint $el.HintInline}}<small style="color:#94a3b8;font-size:11px">{{$el.Hint}}</small>{{end}}
  {{if $el.HiddenWhen}}</fieldset>{{else}}</div>{{end}}
{{else if eq (str $el.Kind) "СтраницаКоманднаяПанель"}}
  {{/* пропускаем — отрисовывается через toolbar в обвязке формы */}}
{{else if eq (str $el.Kind) "КоманднаяПанель"}}
  {{/* пропускаем — отрисовывается через toolbar в обвязке формы */}}
{{else}}
  <div class="form-group" style="background:#fef9c3;padding:8px;border-radius:6px;font-size:11px;color:#92400e">
    Элемент «{{$el.Name}}» типа «{{$el.Kind}}»: рендеринг не реализован.
  </div>
{{end}}
{{end}}

{{/* form-header-commands — кнопки формы с placement: header и «? Справка» в строке
     команд документа: сразу после «История» (у новой записи и обработки — в конце
     строки). Освобождает строку тела формы, где такие кнопки стояли отдельно. */}}
{{define "managed-write-action"}}{{with .}} data-ob-managed-write-action{{if eq . "true"}} disabled{{end}}{{end}}{{end}}

{{define "form-header-element"}}{{$page := .Page}}{{$it := .Item}}{{$tableName := ""}}{{$tableRO := false}}{{with $it.Table}}{{$tableName = canonicalFormTableName $page.Form $page.Entity (dpField .DataPath)}}{{$tableRO = or (not $page.CanWrite) (elReadOnly $page .) (adminOnlyLocked $page .)}}{{end}}{{template "managed-element" (dict "El" $it.Element "Ctx" $page "HeaderPass" true "TableName" $tableName "TableReadOnly" $tableRO "TableWriteDenied" (and $it.Table (not $page.CanWrite)))}}{{end}}
{{/* Во всплывающей форме строки команд нет: там только кнопки, поля остаются в теле. */}}
{{define "form-header-commands"}}{{$page := .}}{{if .IsPopup}}<span class="ob-header-commands">{{range formHeaderButtons .Form}}{{template "form-header-element" (dict "Item" . "Page" $page)}}{{end}}{{template "document-hierarchy-command" .}}</span>{{else}}<span class="ob-header-commands">{{range formHeaderElements .Form "header"}}{{template "form-header-element" (dict "Item" . "Page" $page)}}{{end}}{{template "document-hierarchy-command" .}}</span>{{template "context-help" .}}<span class="ob-header-commands">{{range formHeaderElements .Form "header_end"}}{{template "form-header-element" (dict "Item" . "Page" $page)}}{{end}}</span>
{{/* Поля, перенесённые в строку команд, в теле формы не видны. */}}<style>{{range formHeaderElements .Form "header"}}{{if and (ne (str .Element.Kind) "Кнопка") (ne (str .Element.Kind) "Аудиоплеер")}}#main-form [data-ob-el="{{.Element.Name}}"]{display:none !important}{{end}}{{end}}{{range formHeaderElements .Form "header_end"}}{{if and (ne (str .Element.Kind) "Кнопка") (ne (str .Element.Kind) "Аудиоплеер")}}#main-form [data-ob-el="{{.Element.Name}}"]{display:none !important}{{end}}{{end}}</style>{{end}}{{end}}
{{define "managed-form-notices"}}
{{range .SavedFormNotices}}<div class="msg-info" role="status" data-ob-saved-form-message="{{.ID}}">{{.Text}}</div>{{end}}
{{if .Error}}<div class="error">{{.Error}}</div>{{end}}
{{if .RunError}}<div class="error">{{.RunError}}</div>{{end}}
{{if .Messages}}{{range .Messages}}{{if msgError .}}<div class="error msg-important">{{msgText .}}</div>{{else}}<div class="msg-info">{{msgText .}}</div>{{end}}{{end}}{{end}}
{{if .FormWarnings}}{{range .FormWarnings}}<div class="msg-info">{{.}}</div>{{end}}{{end}}

{{if not .IsProcessor}}{{template "stage-route" .}}{{end}}
{{end}}

{{define "page-managed-form"}}
{{template "head" .}}{{if not (or .IsPopup .EmbeddedReportSettings)}}{{template "nav" .}}{{end}}
{{if .EmbeddedReportSettings}}<style>.ob-form-head,.ob-form-actions,[data-ob-form-footer-close]{display:none!important}.ob-embedded main{padding-top:0}</style>{{end}}
{{if .TabTitle}}<meta name="ob-tab-title" content="{{.TabTitle}}">{{end}}
<style>
/* density: compact (form.density) — плотная раскладка ЭТОЙ формы: поле 28px,
   шрифт 13px, подпись 11px, меньшие отступы групп и вкладок. Класс стоит на
   <html> документа формы (каждая вкладка — свой документ), поэтому другие
   страницы системы не меняются. Выравнивание кнопок и флажков в горизонтальной
   группе пересчитано под новую высоту подписи (13+2 вместо 18+5). */
.ob-density-compact .form-group{margin-bottom:6px}
.ob-density-compact label{font-size:11px;line-height:13px;margin-bottom:2px}
.ob-density-compact input[type=text],.ob-density-compact input[type=datetime-local],.ob-density-compact input[type=date],.ob-density-compact input[type=number],.ob-density-compact select{height:28px;padding:3px 8px;font-size:13px;border-radius:5px}
.ob-density-compact textarea{font-size:13px;padding:4px 8px}
.ob-density-compact .btn{padding:4px 10px;font-size:13px}
/* У групп и отдельных страниц исходные отступы заданы inline, как у вкладок. */
.ob-density-compact .form-group-box:not(.ob-group-plain){padding:6px 10px 8px !important;margin-bottom:8px !important}
.ob-density-compact .managed-tabs{padding:8px 10px !important;margin-bottom:8px !important}
.ob-density-compact .managed-tab-headers{margin-bottom:8px !important}
.ob-density-compact .managed-tab-btn{padding:5px 12px;font-size:13px}
.ob-density-compact .managed-group-horizontal>.managed-group-body{gap:8px}
.ob-density-compact .managed-group-horizontal>.managed-group-body>.form-group>label{line-height:13px}
.ob-density-compact .managed-group-horizontal>.managed-group-body:has(>.form-group:not([style*="display:none"]):not([style*="display: none"])>label)>.managed-btn,.ob-density-compact .managed-group-horizontal>.managed-group-body:has(>.form-group:not([style*="display:none"]):not([style*="display: none"])>label)>.managed-btn-layout{margin-top:15px}
.ob-density-compact .managed-group-horizontal>.managed-group-body>.form-group.managed-checkbox{margin-top:20px}
.ob-density-compact .tp-table th{padding:4px 6px;font-size:11px}
.ob-density-compact .tp-table td{padding:2px 4px}
.ob-density-compact .tp-table input{height:24px;padding:2px 6px;font-size:13px}
.ob-density-compact h3{margin:6px 0 4px !important;font-size:13px !important}
.ob-density-compact .ob-form-head{margin-bottom:6px !important}
.ob-density-compact .ob-form-head h2{font-size:17px}
.ob-density-compact .ob-form-actions{margin-bottom:6px !important}
.ob-density-compact main>.card{padding:8px}
.ob-density-compact main{padding:8px}
/* Keep the heading and commands in one block, above the scrolling card. */
.ob-header-inline main:not(.ob-object-form),
.ob-object-inline-header{display:flex;flex-wrap:wrap;align-items:center;align-content:flex-start;column-gap:12px}
.ob-header-inline main:not(.ob-object-form)>*{flex:1 1 100%;order:3}
.ob-header-inline :is(main:not(.ob-object-form),.ob-object-inline-header)>.ob-form-head{display:contents !important}
.ob-header-inline :is(main:not(.ob-object-form),.ob-object-inline-header)>.ob-form-head>h2{flex:0 1 auto;order:0;margin-bottom:0;min-width:0}
.ob-header-inline :is(main:not(.ob-object-form),.ob-object-inline-header)>.ob-form-actions{flex:1 1 0;order:1;min-width:0;margin-bottom:0 !important}
.ob-header-inline :is(main:not(.ob-object-form),.ob-object-inline-header)>.ob-form-head>a{flex:0 0 auto;order:2;margin-left:auto}
.ob-header-inline main:not(.ob-object-form)>.ob-form-head~*:not(.ob-form-actions){margin-top:8px}
.ob-object-inline-header{position:sticky;top:0;z-index:4;flex:0 0 auto;min-width:0;padding:4px 0;background:inherit}
.ob-object-inline-header{background:#f5f5f5}
body[data-theme="dark"] .ob-object-inline-header{background:#111827}
.ob-object-inline-header~.ob-object-form-card{margin-top:8px;min-width:0}
.ob-density-compact .managed-control-row>button,.ob-density-compact .managed-control-row>a{height:28px;min-width:28px;padding:0 8px;font-size:12px;display:inline-flex;align-items:center;justify-content:center}
/* density: dense — ещё плотнее compact: поле 25px, шрифт 12.5px, подпись
   10.5px. На <html> стоят оба класса, поэтому всё, что dense не задаёт
   (табличные части, вкладки), остаётся как в compact; правила ниже идут
   после compact и перекрывают его при той же специфичности. В горизонтальной
   группе кнопка встаёт вровень с верхом поля (подпись 12+1, у compact — 13+2),
   флажок (13px) — по центру поля 25px: 13 + 6 (замер в браузере). */
.ob-density-dense .form-group{margin-bottom:3px}
.ob-density-dense label{font-size:10.5px;line-height:12px;margin-bottom:1px}
.ob-density-dense input[type=text],.ob-density-dense input[type=datetime-local],.ob-density-dense input[type=date],.ob-density-dense input[type=number],.ob-density-dense select{height:25px;padding:2px 7px;font-size:12.5px}
.ob-density-dense textarea{font-size:12.5px;padding:3px 7px}
.ob-density-dense .btn{padding:3px 9px;font-size:12.5px}
.ob-density-dense .form-group-box:not(.ob-group-plain){padding:4px 8px 5px !important;margin-bottom:5px !important}
.ob-density-dense .managed-group-horizontal>.managed-group-body{gap:6px}
.ob-density-dense .managed-group-horizontal>.managed-group-body>.form-group>label{line-height:12px}
.ob-density-dense .managed-group-horizontal>.managed-group-body:has(>.form-group:not([style*="display:none"]):not([style*="display: none"])>label)>.managed-btn,.ob-density-dense .managed-group-horizontal>.managed-group-body:has(>.form-group:not([style*="display:none"]):not([style*="display: none"])>label)>.managed-btn-layout{margin-top:13px}
.ob-density-dense .managed-group-horizontal>.managed-group-body>.form-group.managed-checkbox{margin-top:19px}
.form-group>label.ob-field-label-hidden{
  position:absolute;width:1px;height:1px;margin:-1px;padding:0;overflow:hidden;clip-path:inset(50%);white-space:nowrap
}
.ob-view-text-label{font-size:12px;color:#64748b;margin-bottom:2px}
.ob-view-text-value{color:#1e293b;white-space:pre-wrap;overflow-wrap:anywhere}
.ob-view-text.ob-text-colored>.ob-view-text-value{color:var(--ob-text-color)}
/* Opt-in compact layout for forms with short controls and tightly spaced rows. */
main.ob-object-form:has(#main-form[data-ob-compact-labels]){
  box-sizing:border-box;width:750px;max-width:100%;min-width:0;
  flex:none;align-self:flex-start;max-height:100%
}
main.ob-object-form:has(#main-form[data-ob-compact-labels])>.ob-object-form-card{flex:0 0 auto}
.ob-density-dense main.ob-object-form:has(#main-form[data-ob-compact-labels]){padding-bottom:2px}
.ob-object-form-card:has(>#main-form[data-ob-compact-labels]) .ob-object-form-footer{padding-top:2px}
.form-group>label.ob-field-label-hidden~input[inputmode=decimal]{text-align:right}
#main-form[data-ob-compact-labels] .ob-view-text{display:flex;align-items:baseline;gap:5px;margin:0;min-width:0}
#main-form[data-ob-compact-labels] .ob-view-text-label{margin:0}
#main-form[data-ob-compact-labels] .ob-view-text-value{white-space:nowrap}
:is(#main-form[data-ob-compact-labels],#main-form .ob-compact-labels) .form-group:has(>label):not(.managed-checkbox,.ob-el-fill){
  display:flex;align-items:center;gap:5px;margin:0;min-width:0
}
:is(#main-form[data-ob-compact-labels],#main-form .ob-compact-labels) .form-group:has(>label):not(.managed-checkbox)>label{
  flex:0 0 auto;max-width:66%;line-height:1.05;margin:0
}
:is(#main-form[data-ob-compact-labels],#main-form .ob-compact-labels) .form-group:has(>label)>:is(input:not([type=checkbox]),select,textarea,.managed-control-row){
  flex:1 1 0;min-width:0;max-width:100%;width:0;margin:0
}
:is(#main-form[data-ob-compact-labels],#main-form .ob-compact-labels) .managed-control-row>select{min-width:0}
:is(#main-form[data-ob-compact-labels],#main-form .ob-compact-labels) :is(input[type=text],input[type=number],input[type=date],input[type=datetime-local],select,.managed-control-row>button){
  min-height:20px;height:21px;padding-block:0
}
:is(#main-form[data-ob-compact-labels] .managed-group-horizontal,#main-form .managed-group-horizontal.ob-compact-labels)>.managed-group-body{
  align-items:center;gap:4px
}
:is(#main-form[data-ob-compact-labels] .managed-group-horizontal,#main-form .managed-group-horizontal.ob-compact-labels)>.managed-group-body>:is(.managed-checkbox,.managed-btn,.managed-btn-layout){
  align-self:center;margin-top:0
}
#main-form[data-ob-compact-labels] .managed-tabs{padding:5px!important;margin-bottom:5px!important}
#main-form[data-ob-compact-labels] .managed-tab-buttons{margin-bottom:4px}
#main-form[data-ob-compact-labels] .form-decoration{padding-block:1px!important}
.ob-density-dense h3{margin:4px 0 2px !important}
.ob-density-dense .ob-form-head{margin-bottom:4px !important}
.ob-density-dense main>.card{padding:6px}
.ob-density-dense main{padding:6px}
.ob-density-dense .managed-control-row>button,.ob-density-dense .managed-control-row>a{height:25px;min-width:25px;padding:0 7px}
/* choice_free_input: строка ввода со своим списком вариантов. */
.ob-free-choice{position:relative;display:flex;align-items:stretch}
.ob-free-choice>input{flex:1 1 auto;min-width:0;border-top-right-radius:0;border-bottom-right-radius:0}
.ob-free-choice-btn{flex:0 0 auto;width:28px;border:1px solid #e2e8f0;border-left:none;border-radius:0 7px 7px 0;background:#f8fafc;color:#475569;cursor:pointer;font-size:12px;padding:0}
.ob-free-choice-btn:disabled{cursor:default;opacity:.5}
.ob-free-choice-list{position:absolute;top:100%;left:0;right:0;z-index:60;max-height:240px;overflow-y:auto;background:#fff;border:1px solid #cbd5e1;border-radius:6px;box-shadow:0 6px 18px rgba(15,23,42,.12);margin-top:2px}
.ob-free-choice-opt{padding:6px 10px;cursor:pointer;font-size:13px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.ob-free-choice-opt.active,.ob-free-choice-opt:hover{background:#eef4ff}
.ob-free-choice-opt[hidden]{display:none}
.ob-grid[data-ob-choice-error="1"] { outline: 2px solid #dc2626; }
/* deadline_warn: поле-срок подсвечивается по часам браузера (obDeadlineTick). */
input.ob-deadline-soon,.form-group input.ob-deadline-soon[readonly]{background:#fef3c7 !important;border-color:#f59e0b !important;color:#92400e !important}
input.ob-deadline-over,.form-group input.ob-deadline-over[readonly]{background:#fee2e2 !important;border-color:#ef4444 !important;color:#991b1b !important;font-weight:600}
.ob-header-commands{display:contents}
.ob-saved-phone-link{flex:1 1 0;min-width:0;max-width:48rem;padding:0;border:0;background:none;color:inherit;cursor:pointer;text-align:left;text-decoration:underline;font:inherit;font-size:13px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.ob-saved-phone-link[hidden],.ob-saved-phone-menu-button[hidden],.ob-saved-phone-empty[hidden]{display:none}
.ob-header-commands .ob-saved-phone-menu-button{flex:0 0 auto;margin:0;padding:5px 12px;border:1px solid #d990ad;background:#f0bcd0;color:#28212a;font-size:13px;font-weight:600;white-space:nowrap;cursor:pointer}
.ob-header-commands .ob-saved-phone-menu-button:hover{background:#e8a9c2}
.ob-saved-phone-empty{color:#14532d;font-size:13px;font-weight:700;white-space:nowrap}
.ob-saved-phone-menu{position:fixed;inset:auto;margin:0;box-sizing:border-box;width:max-content;max-width:calc(100vw - 24px);max-height:min(50vh,320px);overflow:auto;padding:0;border:1px solid #cbd5e1;border-radius:6px;background:#fff;color:#1f2937;font-size:13px;box-shadow:0 8px 26px #0f172a30}
.ob-saved-phone-menu:not([popover]){z-index:90}
.ob-saved-phone-menu table{border-collapse:collapse;min-width:100%}
.ob-saved-phone-menu th,.ob-saved-phone-menu td{padding:7px 10px;text-align:left;border-bottom:1px solid #e2e8f0;white-space:nowrap}
.ob-saved-phone-menu th{position:sticky;top:0;background:#f8fafc;font-weight:600}
.ob-saved-phone-menu-link-row{cursor:pointer}
.ob-saved-phone-menu-link-row:hover,.ob-saved-phone-menu-link-row:focus-within{background:#fce7f0}
.ob-saved-phone-menu td button{border:0;padding:0;background:none;color:#164274;font:inherit;text-decoration:underline;cursor:pointer}
.ob-saved-phone-menu td:nth-child(3),.ob-saved-phone-menu td:nth-child(4){max-width:24ch;overflow:hidden;text-overflow:ellipsis}
.ob-header-field{display:inline-flex;align-items:baseline;gap:4px;min-width:0;max-width:420px;font-size:13px;color:#64748b;white-space:nowrap}
.ob-header-field-value{color:#1f2937;overflow:hidden;text-overflow:ellipsis;min-width:0}
.ob-header-commands .managed-btn,.ob-header-commands .managed-btn-layout{margin:0}
.ob-header-commands .managed-btn{padding:5px 12px;font-size:13px}
/* ПослеОткрытия: пока грузятся данные элемента — индикатор поверх него. */
.ob-loading{position:relative;pointer-events:none}
.ob-loading::after{content:"";position:absolute;inset:0;background:rgba(255,255,255,.55) no-repeat center/28px 28px url("data:image/svg+xml,%3Csvg xmlns=%27http://www.w3.org/2000/svg%27 viewBox=%270 0 50 50%27%3E%3Ccircle cx=%2725%27 cy=%2725%27 r=%2720%27 fill=%27none%27 stroke=%27%233b82f6%27 stroke-width=%275%27 stroke-dasharray=%2790 60%27%3E%3CanimateTransform attributeName=%27transform%27 type=%27rotate%27 from=%270 25 25%27 to=%27360 25 25%27 dur=%27.9s%27 repeatCount=%27indefinite%27/%3E%3C/circle%3E%3C/svg%3E");border-radius:8px;z-index:5}
.ob-managed-control{border:0;padding:0;min-width:0}
.managed-group-horizontal>.managed-group-body{display:flex;flex-wrap:wrap;gap:12px;align-items:flex-start}
/* scroll_x: ряд действий не рвётся на вторую строку, а прокручивается. */
.managed-group-scrollx>.managed-group-body{flex-wrap:nowrap;overflow-x:auto}
.managed-group-scrollx>.managed-group-body>*{flex-shrink:0}
/* ValueTable с заданной высотой прокручивается внутри своего блока, шапка
   колонок остаётся на месте. overflow:hidden таблицы (скругление углов)
   сделал бы её саму контейнером прокрутки, и sticky шапка не держалась бы. */
.ob-hint{display:inline-block;margin-left:4px;color:#94a3b8;font-size:12px;font-weight:400;cursor:help}
  .ob-vt-resize-layout{position:relative}
  .ob-vt-resize-scroll{overflow-x:auto}
  table[data-ob-vt-layout]{table-layout:fixed;max-width:none;min-width:0}
  table[data-ob-vt-layout] th[data-ob-vt-width-field]{box-sizing:border-box;position:relative}
  table[data-ob-vt-layout] tbody td{padding-inline:2px}
  table[data-ob-vt-layout] tbody input[readonly]{padding-inline:0}
  .ob-vt-resize-scroll[data-ob-vt-rows] table[data-ob-vt-layout] th[data-ob-vt-width-field]{position:sticky}
  .ob-vt-width-handle{position:absolute;inset-block:0;inset-inline-end:0;width:7px;cursor:col-resize;touch-action:none;user-select:none}
  .ob-vt-width-reset{position:absolute;inset-inline-end:0;top:0;z-index:2;padding-block:1px}
  .ob-vt-width-reset[hidden]{display:none}
.managed-vt-scroll{overflow-y:auto}
.managed-vt-scroll>.tp-table{overflow:visible;margin-bottom:0}
.managed-vt-scroll>.tp-table thead th{position:sticky;top:0;z-index:1}
.managed-vt-rows{overflow-y:auto;margin-bottom:12px;border:1px solid #e2e8f0;border-radius:6px}
.managed-vt-rows>.tp-table{overflow:visible;margin-bottom:0}
.managed-vt-rows>.tp-table thead th{position:sticky;top:0;z-index:1}
.ob-managed-table,.ob-managed-vt{display:flex;flex-direction:column;min-width:0;max-width:100%}
.ob-managed-table{--ob-table-paper:#fff;--ob-table-rule:#cbd5e1}
/* The enhanced table header follows the application-list widget palette. */
body .ob-managed-table .tp-table th,
body .ob-managed-table .ob-grid :is(.slick-header-columns,.slick-header-column){background:#dbeafe}
.ob-managed-table .tp-table th,.ob-managed-table .ob-grid .slick-header-column{color:#0f172a;font-weight:700}
body .ob-managed-table .tp-table th,
body .ob-managed-table .ob-grid .slick-header-columns{border-bottom-color:#93c5fd}
.ob-managed-table-fit{flex:1 0 100%;width:100%}
.ob-managed-table :is(.ob-grid,.ob-table-rows){order:1;width:100%;box-sizing:border-box;background:var(--ob-table-paper)}
.ob-managed-table :is(.tp-table tbody,.slick-viewport){background:var(--ob-table-paper);color:#0f172a}
.ob-managed-table .ob-table-rows{position:relative;min-height:120px;border:1px solid var(--ob-table-rule);border-radius:5px}
.ob-managed-table .ob-table-rows:is([data-ob-vt-rows],[data-ob-tp-visible-rows]){min-height:0}
#main-form .ob-compact-section{padding:3px 6px!important;margin-bottom:3px!important}
#main-form .ob-compact-section.ob-group-plain{padding:0!important;margin-bottom:0!important}
#main-form .ob-compact-section>.managed-tab-headers{margin-bottom:3px!important}
#main-form .ob-compact-section>.managed-tab-headers .managed-tab-btn{padding-block:3px}
#main-form .ob-compact-section.managed-group-horizontal>.managed-group-body{
  column-gap:8px;row-gap:3px;
}
#main-form .ob-compact-section.ob-equal-columns>.managed-group-body>.form-group{
  min-width:0;
}
#main-form .ob-compact-table{display:grid;grid-template-columns:auto 1fr;gap:3px 8px;align-items:center}
#main-form .ob-compact-table>.ob-table-title{margin:0!important}
#main-form .ob-compact-table>.ob-table-row-toolbar{justify-self:start;margin:0!important}
#main-form .ob-compact-table>:is(.ob-grid,.ob-table-rows){grid-column:1/-1}

.ob-managed-vt>.ob-table-rows:not([data-ob-fit-grid]){flex:1 1 auto}
.ob-managed-table .tp-table{display:table;margin-bottom:0;border:0;border-radius:0;overflow:visible}
.ob-managed-table .tp-table :is(th,td),.ob-managed-table .slick-cell{border-right:1px solid var(--ob-table-rule)}
.ob-managed-table .tp-table td,.ob-managed-table .slick-cell{border-bottom:1px solid var(--ob-table-rule)}
.ob-managed-table .ob-table-row-toolbar{align-self:flex-start;margin:0 0 4px!important}
.ob-managed-table div.ob-table-row-toolbar:not(:has(button)){display:none!important}
.ob-table-grid-paper{position:absolute;pointer-events:none}
.tp-table .ob-vt-empty td{color:#94a3b8;font-style:italic;text-align:center;padding:10px}
.tp-table input[readonly]{text-overflow:ellipsis}
.ob-form-action-spacing .managed-group-horizontal:not(.ob-equal-columns)>.managed-group-body:has(>.managed-btn,>.managed-btn-layout){gap:4px;padding-block:2px}
.ob-form-action-spacing .managed-command-bar{gap:4px !important}
.ob-form-action-spacing .btn-app-secondary{background:#f8fafc;color:#334155;box-shadow:inset 0 0 0 1px #a6b8ce}
.ob-form-action-spacing .btn-app-secondary:hover:not(:disabled){background:#e2e8f0}
.ob-form-action-spacing .btn-app-danger{background:#fee2e2;color:#991b1b;box-shadow:inset 0 0 0 1px #fca5a5}
.ob-form-action-spacing .btn-app-danger:hover:not(:disabled){background:#fecaca}

/* Поле в горизонтальной группе не растягивается на всю строку: иначе одинокое
   поле уезжало во всю ширину, а кнопка рядом с ним — к правому краю экрана. */
.managed-group-horizontal>.managed-group-body>.form-group{flex:0 1 260px;min-width:180px;margin-bottom:0}
/* Колонка-группа внутри горизонтальной группы делит ширину строки: растягивается
   вместе с окном и сжимается вместе с ним. min-width:0 — иначе флекс-элемент не
   становится уже своего содержимого и выталкивает соседнюю колонку на следующую
   строку. Без flex-grow колонки занимали ширину по содержимому, и на широком
   экране справа от формы оставалось пустое место в половину окна.
   Явная ширина группы (width, см. FormElement.Width) правило перебивает: там,
   где ширина колонки задана, растягивать её не надо. */
.managed-group-horizontal>.managed-group-body>.form-group-box{min-width:0;flex:1 1 auto}
/* Управляемая форма — рабочий экран, а не статья: карточка занимает всю ширину
   рабочей области, а не 1400px, иначе на широком мониторе половина экрана
   пустует. Списки и прочие страницы ограничение сохраняют. */
main>.card{max-width:none}
.managed-group-horizontal>.managed-group-body>.form-decoration,.managed-group-horizontal>.managed-group-body>button,.managed-group-horizontal>.managed-group-body>.managed-btn-layout,.managed-group-horizontal>.managed-group-body>.form-picture{flex:0 0 auto}
/* Кнопка формы: отступы задаются классом, а не inline-стилем — иначе правило
   выравнивания в горизонтальной группе ниже проигрывало бы по приоритету. */
.managed-btn{margin:6px 4px 6px 0}
[data-ob-accent-tab-buttons]{
  --ob-tab-action-bg:#d5e6fc;--ob-tab-action-border:#85a9d2;
  --ob-tab-action-text:#163655;--ob-tab-action-hover:#bdd9fa;
}
@media(prefers-color-scheme:dark){
  body:not([data-theme="light"]) [data-ob-accent-tab-buttons]{
    --ob-tab-action-bg:#25466c;--ob-tab-action-border:#5b84b5;
    --ob-tab-action-text:#eaf4ff;--ob-tab-action-hover:#305882;
  }
}
body[data-theme="dark"] [data-ob-accent-tab-buttons]{
  --ob-tab-action-bg:#25466c;--ob-tab-action-border:#5b84b5;
  --ob-tab-action-text:#eaf4ff;--ob-tab-action-hover:#305882;
}
[data-ob-accent-tab-buttons] .managed-tab-content .managed-btn{
  font-weight:650;
}
[data-ob-accent-tab-buttons] .managed-tab-content .managed-btn:is(.btn-secondary,.btn-app-secondary):not([style*="background"]){
  background:var(--ob-tab-action-bg);border:1px solid var(--ob-tab-action-border);color:var(--ob-tab-action-text);
}
[data-ob-accent-tab-buttons] .managed-tab-content .managed-btn:is(.btn-secondary,.btn-app-secondary):disabled:not([style*="background"]){
  opacity:.64;
}
[data-ob-accent-tab-buttons] .managed-tab-content .managed-btn:is(.btn-secondary,.btn-app-secondary):hover:not(:disabled,[style*="background"]){
  background:var(--ob-tab-action-hover);
}
/* Кнопка со своим фоном (ключ background): цвет задан inline, поэтому
   наведение стандартной кнопки его не меняет — затемняем фильтром. */
.managed-btn[style*="background"]:hover:not(:disabled){filter:brightness(.94)}
/* У кнопки с layout внешний блок — именно эта обёртка. max-content оставляет
   ей собственную ширину, поэтому auto-margin у center/right действительно
   сдвигает кнопку и вне flex-группы; заданные width/stretch из inline-стиля
   по приоритету перебивают это значение. */
.managed-btn-layout{width:max-content;max-width:100%;margin:6px 4px 6px 0}
.managed-btn-layout>.managed-btn{width:100%;height:100%;margin:0}
/* Картинка, как и кнопка, выравнивается внешней обёрткой. Без собственной
   ширины блочная обёртка занимает всю строку, и auto-margin визуально ничего
   не меняет. */
.form-picture{width:max-content;max-width:100%}
/* Кнопка встаёт вровень с полем, а не с его меткой: метка занимает
   line-height 18px + margin-bottom 5px (см. label в общем стиле), а разницу
   высот кнопки (30px) и поля (39px) добираем до общей средней линии. */
.managed-group-horizontal>.managed-group-body>.form-group>label{line-height:18px}
.managed-group-horizontal>.managed-group-body>.managed-btn,.managed-group-horizontal>.managed-group-body>.managed-btn-layout{align-self:flex-start;margin:0}
/* Отступ под метку — только когда в ряду есть ВИДИМОЕ поле с меткой: ряд из
   одних кнопок (панель действий) иначе получал пустую полосу высотой с метку.
   Скрытое поле (hidden_when: сервер пишет display:none, клиент — display:
   none) выравнивания не требует. */
.managed-group-horizontal>.managed-group-body:has(>.form-group:not([style*="display:none"]):not([style*="display: none"])>label)>.managed-btn,.managed-group-horizontal>.managed-group-body:has(>.form-group:not([style*="display:none"]):not([style*="display: none"])>label)>.managed-btn-layout{margin-top:27px}
/* Флажок без метки сверху выравниваем по той же линии, что и поля рядом. */
/* Флажок в горизонтальной группе занимает ширину СВОЕЙ подписи, а не общую
   колонку 260px: с ней «Причина обращения ☐СПАМ» уже не помещались в строку
   (260+12+260 против 482 доступных) и флажок переносился под поле — ровно там,
   где в 1С он стоит справа от поля. */
.managed-group-horizontal>.managed-group-body>.form-group.managed-checkbox{align-self:flex-start;margin-top:27px;flex:0 0 auto;min-width:0}
/* Compact rows use inline labels. The density offsets for top labels
   would push buttons and checkboxes below their neighboring fields. */
#main-form .managed-group-compact-row>.managed-group-body{align-items:center;flex-wrap:nowrap;gap:4px;padding-block:0;overflow-x:auto}
#main-form .managed-group-compact-row:not(.managed-group-scrollx)>.managed-group-body>.form-group:not(.managed-checkbox){flex-shrink:1!important;min-width:48px!important}
#main-form .managed-group-compact-row>.managed-group-body>:is(.managed-checkbox,.managed-btn,.managed-btn-layout){align-self:center;margin:0}
#main-form .managed-group-compact-row>.managed-group-body>.form-decoration{white-space:nowrap;min-width:max-content!important;margin:0;padding-block:0!important}
#main-form fieldset.managed-group-compact-row:not(.ob-group-plain){padding-block:2px!important;margin-block:0 3px!important}
/* Нередактируемое поле — это ЗНАЧЕНИЕ, а не ввод: убираем стрелку списка и
   гасим рамку, чтобы результат команды не читался как незаполненное поле.
   Флажок и переключатель исключены: appearance:none стирает сам квадратик,
   и нередактируемая галка превращалась в подпись без индикатора. */
.form-group input[readonly],.form-group input:disabled:not([type=checkbox]):not([type=radio]),.form-group select:disabled,.form-group textarea[readonly]{
  background:#f8fafc;border-color:#eef2f7;color:#334155;cursor:default;opacity:1;-webkit-appearance:none;appearance:none}
/* Фон и рамка ввода ПолеВвода (background / border_color): поле окрашено
   всегда, в том числе нередактируемое, поэтому правило сильнее readonly выше. */
.form-group.ob-field-bg input:not([type=checkbox]):not([type=radio]),.form-group.ob-field-bg select,.form-group.ob-field-bg textarea{background:var(--ob-field-bg)}
.form-group.ob-field-border input:not([type=checkbox]):not([type=radio]),.form-group.ob-field-border select,.form-group.ob-field-border textarea{border-color:var(--ob-field-border)}
/* text_color / importance: error у поля ввода (.ob-text-colored): input, select
   и textarea цвет родителя не наследуют, поэтому цвет передаётся им явно —
   и нередактируемому полю тоже, иначе правило выше вернуло бы серый. */
.form-group.ob-text-colored>label,.form-group.ob-text-colored input,.form-group.ob-text-colored select,.form-group.ob-text-colored textarea{color:var(--ob-text-color);-webkit-text-fill-color:var(--ob-text-color)}
/* Раскладка элемента (#1185): height задаёт высоту ВНЕШНЕГО блока, а тянуться
   на остаток должен сам ввод — иначе «высота 200» растянула бы пустое место под
   полем, оставив поле прежним. Подпись сверху сохраняет свою высоту. */
.form-group.ob-el-fill{display:flex;flex-direction:column}
.form-group.ob-el-fill>label{flex:0 0 auto}
.form-group.ob-el-fill>input,.form-group.ob-el-fill>select,.form-group.ob-el-fill>textarea,.form-group.ob-el-fill>div{flex:1 1 auto;min-height:0}
/* У ссылки и file-пути непосредственный flex-item — строка с кнопками. Она уже
   получает остаток высоты правилом выше; это правило доводит его до самого
   select/input, не растягивая соседние кнопки выбора. */
.form-group.ob-el-fill>.managed-control-row>.managed-fill-control{height:100%;min-height:0}
/* Сетевой сбой зависимого подбора виден прямо на поле, но не раскрывает
   локальный полный список: ui.js оставляет прежние варианты и значение. */
select[data-ref-choice-context][data-ob-choice-loading="1"]{cursor:progress}
select[data-ref-choice-context][data-ob-choice-error="1"]{border-color:#dc2626;background:#fef2f2;box-shadow:0 0 0 1px #fecaca}
` + metadata.FormEqualColumnsCSS + `
/* A flexible card inside header_inline must also shrink below min-content. */
main:has(#main-form .ob-equal-columns.ob-equal-columns-conditional)>.card,
#main-form:has(.ob-equal-columns.ob-equal-columns-conditional)>:is(.form-group-box,.managed-tabs),
.ob-equal-columns.ob-equal-columns-conditional>.managed-group-body :is(.form-group-box,.form-group,.managed-group-body){box-sizing:border-box;min-width:0;max-width:100%}
@media (max-height:740px) {
  .ob-density-compact main:has(#main-form .ob-equal-columns.ob-equal-columns-conditional),
  .ob-density-compact main:has(#main-form .ob-equal-columns.ob-equal-columns-conditional)>.card{padding:6px}
  .ob-density-compact main.ob-object-form:has(#main-form .ob-equal-columns.ob-equal-columns-conditional),
  .ob-density-compact main.ob-object-form:has(#main-form .ob-equal-columns.ob-equal-columns-conditional)>.card{padding:4px}
  .ob-header-inline main.ob-object-form:has(#main-form .ob-equal-columns.ob-equal-columns-conditional)>.ob-object-form-card{margin-top:4px}
  .ob-object-form-card:has(.ob-equal-columns.ob-equal-columns-conditional)>#main-form>[data-ob-managed-footer]{padding-top:4px}
  .ob-density-compact #main-form:has(.ob-equal-columns.ob-equal-columns-conditional) .form-group-box:not(.ob-group-plain){padding-block:4px 5px!important;margin-bottom:5px!important}
  .ob-density-compact #main-form:has(.ob-equal-columns.ob-equal-columns-conditional)>[data-ob-managed-footer]{margin-top:8px!important}
}
</style>
{{if hasGridTP .Form}}
<link rel="stylesheet" href="/vendor/slickgrid/slick.grid.css">
<link rel="stylesheet" href="/vendor/slickgrid/slick-default-theme.css">
<style>
.ob-grid{font-size:13px;border:1px solid #cbd5e1;border-radius:6px;overflow:hidden}
.ob-grid .slick-header-columns{background:#eef2f7;border-bottom:2px solid #cbd5e1}
.ob-grid .slick-header-column{font-weight:600;color:#334155;background:#eef2f7;font-size:12px;padding:6px 8px;border-right:1px solid #cbd5e1}
.ob-grid .slick-header-column:hover{background:#e2e8f0}
.ob-grid[data-sg-wrap-headers] .slick-header-column{height:36px;padding:3px 4px;white-space:normal;line-height:13px}
.ob-grid[data-sg-wrap-headers] .slick-column-name{white-space:normal;text-overflow:clip}
.ob-grid .ob-row-number{color:#475569;text-align:right}
#main-form[data-ob-compact-labels] .form-decoration.ob-text-colored{color:var(--ob-text-color)!important}
/* header_background / header_border_color у ТабличнаяЧасть: шапка этой
   таблицы своим цветом — на цветном фоне формы серая шапка сливается со
   строками. SlickGrid, простая таблица и таблица значений. */
.ob-grid.ob-th-bg .slick-header-columns,.ob-grid.ob-th-bg .slick-header-column,.tp-table.ob-th-bg th{background:var(--ob-th-bg)}
.ob-grid.ob-th-border .slick-header-columns,.tp-table.ob-th-border th{border-bottom-color:var(--ob-th-border)}
.ob-grid.ob-th-border .slick-header-column{border-right-color:var(--ob-th-border)}
/* Зебра — на строке; ячейки прозрачны, чтобы фон строки просвечивал. */
.ob-grid .slick-cell{padding:4px 8px;border-right:1px solid #e2e8f0;border-bottom:1px solid #e2e8f0;background:transparent}
.ob-grid .slick-cell.ob-virtual{color:#64748b}
.ob-grid .slick-row.odd{background:#f6f8fb}
.ob-grid .slick-row:hover .slick-cell{background:#eef4ff}
.ob-grid .slick-cell.selected{background:#dbeafe}
.ob-grid .slick-cell.active{box-shadow:inset 0 0 0 2px #3b82f6}
.ob-grid-validation{order:1;margin:0 0 4px;padding:4px 8px;border:1px solid #fca5a5;border-radius:4px;background:#fee2e2;color:#991b1b;font-size:13px}
.ob-grid .slick-cell.editable.invalid{outline:2px solid #dc2626;outline-offset:-2px}
/* Текущая строка — как в 1С: фон держится и после ухода мыши и фокуса.
   SlickGrid ставит класс active строке текущей ячейки и не снимает его при
   щелчке мимо таблицы. Условное оформление задаёт фон с !important, поэтому
   и здесь !important, а селектор специфичнее правил условного оформления
   строки и ячейки: текущую строку видно и на окрашенной. Меняется только фон —
   цвет текста условного оформления сохраняется. */
.ob-grid .grid-canvas .slick-row.active .slick-cell{background:#dbeafe!important}
{{if .Cfg.UIEnhancements}}
.ob-grid .slick-cell.selected,.ob-grid .grid-canvas .slick-row.active .slick-cell{background:#93c5fd!important;box-shadow:inset 0 2px #1d4ed8,inset 0 -2px #1d4ed8}
.ob-grid .grid-canvas .slick-row.active .slick-cell:first-child{border-left:3px solid #1d4ed8}
{{end}}
.ob-grid .slick-footerrow{background:#f1f5f9;border-top:2px solid #cbd5e1}
.ob-grid .slick-footerrow-column{padding:4px 8px;border-right:1px solid #e2e8f0;color:#334155}
.ob-grid .ob-num{text-align:right;font-variant-numeric:tabular-nums}
.ob-grid .ob-ref{color:#2563eb;cursor:pointer}
.ob-grid .ob-ref:hover{text-decoration:underline}
</style>
{{end}}
{{if .FormConditionalCSS}}<style>{{.FormConditionalCSS}}</style>{{end}}
{{template "object-form-layout" .}}
<main{{if .ObjectFormLayout}} class="ob-object-form{{if and .LegacyEntityUI .DiscardOnClose (not .HideFooterClose)}} ob-compact-close{{end}}"{{if and .Form .Form.CompactLabels .Form.CompactWidth}} style="width:{{.Form.CompactWidth}}px"{{end}}{{end}}>
{{$dockedHeader := and .ObjectFormLayout .Form.HeaderInline (not .IsResultForm)}}
{{if $dockedHeader}}<div class="ob-object-inline-header">{{end}}
{{/* В окне формы результата заголовок и крестик рисует оболочка (tabs.go):
     собственная шапка формы дала бы второй заголовок и второй ×. */}}
{{if not .ProcessorWindow}}<div class="ob-form-head" style="display:{{if .IsResultForm}}none{{else}}flex{{end}};justify-content:space-between;align-items:center;margin-bottom:20px;max-width:1400px">
  <h2 style="margin-bottom:0">
    <span data-ob-form-title>{{if .DisplayTitleConfigured}}{{.RecordTitle}}{{else if .ObjectFormTitle}}{{.ObjectFormTitle}}{{else}}{{if .IsProcessor}}{{.Processor.DisplayName $.Lang}}{{else}}{{if .IsNew}}{{t $.Lang "Создать"}} — {{.Entity.DisplayName $.Lang}}{{else}}{{if .RecordTitle}}{{.RecordTitle}}{{else}}{{t $.Lang "Редактировать"}} — {{.Entity.DisplayName $.Lang}}{{end}}{{end}}{{end}}{{end}}</span>
    {{if .LegacyEntityUI}}<span style="font-size:11px;color:#10b981;background:#d1fae5;padding:2px 8px;border-radius:10px;vertical-align:middle;font-weight:500" title="Управляемая форма из forms/{{if .IsProcessor}}{{lower .Processor.Name}}{{else}}{{lower .Entity.Name}}{{end}}/">◇ managed</span>{{end}}
  </h2>
  {{/* «? Справка» у формы в строке команд рядом с «История»; у всплывающей
       формы этой строки нет — справка остаётся в заголовке. */}}
  {{if .IsPopup}}{{template "context-help" .}}{{end}}
  {{if .IsPopup}}
  <a href="#" data-ob-ref-cancel title="Закрыть" style="font-size:22px;line-height:1;color:#94a3b8;text-decoration:none;padding:2px 8px;border-radius:5px;background:#f1f5f9;font-weight:300">×</a>
  {{else}}
  <a href="{{if .IsProcessor}}/ui/{{else}}{{.ListReturnURL}}{{end}}" data-ob-close-tab title="Закрыть" style="font-size:22px;line-height:1;color:#94a3b8;text-decoration:none;padding:2px 8px;border-radius:5px;background:#f1f5f9;font-weight:300">×</a>
  {{end}}
</div>{{end}}
{{if not $dockedHeader}}{{template "managed-form-notices" .}}{{end}}

{{if not .IsPopup}}
<div class="ob-form-actions" style="display:flex;align-items:center;gap:8px;margin-bottom:16px;flex-wrap:wrap">
  {{if .IsProcessor}}
  {{/* Кнопка «Выполнить» скрыта: managed-форма использует свои кнопки (Предпросмотр, Записать, ЗаписатьИПровести) */}}
  {{else}}
  {{if not .LegacyEntityUI}}
  {{if or .Entity.Posting (not .IsNew)}}
    <div class="entity-command-group" role="group" aria-label="{{t .Lang "Действия"}}">
      {{template "document-form-post-commands" .}}
      {{if formActionVisible .Form "copy"}}{{template "entity-form-copy-command" .}}{{end}}
      {{if not (deleteHidden .Form)}}{{template "entity-form-mark-command" .}}{{end}}
    </div>
  {{end}}
  {{end}}
  {{if .Entity.Posting}}
    {{if not .IsNew}}
      {{if eq (index .Values "posted") "true"}}
        <span style="color:#16a34a;font-weight:600;font-size:13px">✓ {{t $.Lang "Проведён"}}</span>
      {{else}}
        <span style="color:#94a3b8;font-size:13px">{{t $.Lang "Не проведён"}}</span>
      {{end}}
    {{end}}
  {{end}}
  {{if and .LegacyEntityUI .Entity.Posting}}
    {{if ne (index .Values "deletion_mark") "true"}}
      {{if .CanPost}}<button class="btn btn-primary" type="submit" name="_action" value="post" form="main-form"{{template "managed-write-action" .WriteActionsReadOnly}}>{{if .Entity.PostCaption}}{{.Entity.PostCaption}}{{else}}{{t $.Lang "Провести"}}{{end}}</button>{{end}}
      {{if and .CanPost (not .Entity.PostAndCloseHidden)}}<button class="btn btn-post" type="button" data-ob-form-close="post" data-ob-close-reason="post_and_close" data-ob-close-href="{{.ListReturnURL}}"{{template "managed-write-action" .WriteActionsReadOnly}} title="Ctrl+Enter" aria-keyshortcuts="Control+Enter">{{if .Entity.PostCaption}}{{.Entity.PostCaption}} и закрыть{{else}}{{t $.Lang "Провести и закрыть"}}{{end}}</button>{{end}}
    {{end}}
    {{if not .IsNew}}
      {{if eq (index .Values "posted") "true"}}
        {{if $.CanUnpost}}<button class="btn btn-sm" style="background:#e2e8f0;color:#374151" form="form-unpost" type="submit">{{t $.Lang "Отменить проведение"}}</button>{{end}}
      {{end}}
    {{end}}
  {{end}}
  {{if .LegacyEntityUI}}
  {{if and .CanDelete (not .IsNew) (eq (index .Values "deletion_mark") "true")}}
    <form method="POST" action="/ui/{{lower (str .Entity.Kind)}}/{{.Entity.Name}}/{{.ID}}/delete?mark=0" style="display:inline">
      <button class="btn btn-sm btn-secondary" type="submit">{{t $.Lang "Снять пометку на удаление"}}</button>
    </form>
  {{end}}
  {{end}}
  {{if not .IsNew}}
    {{/* См. комментарий в автогенерируемой карточке: копия — это форма
         создания, а F9 здесь занята копированием строки ТЧ. */}}
    {{if and .LegacyEntityUI .CanCreate (formActionVisible .Form "copy")}}<a href="/ui/{{lower (str .Entity.Kind)}}/{{lower .Entity.Name}}/new?copy={{.ID}}" class="btn btn-sm btn-secondary">{{t $.Lang "Скопировать"}}</a>{{end}}
    <a href="/ui/{{lower (str .Entity.Kind)}}/{{.Entity.Name}}/{{.ID}}/history" class="btn btn-sm btn-secondary">{{t $.Lang "История"}}</a>
    {{template "form-header-commands" .}}
    {{if or .AllPrintForms .HasPrintProc}}
    <div style="position:relative">
      <button type="button" class="btn btn-sm btn-secondary" data-ob-toggle-next>{{t $.Lang "Печать"}} ▾</button>
      <div style="display:none;position:absolute;top:100%;left:0;background:#fff;border:1px solid #e2e8f0;border-radius:8px;box-shadow:0 4px 16px rgba(0,0,0,.1);min-width:200px;z-index:50;margin-top:4px">
        {{range .AllPrintForms}}
        <div style="display:flex;align-items:center;border-bottom:1px solid #f1f5f9">
          <a href="/ui/{{lower (str $.Entity.Kind)}}/{{$.Entity.Name}}/{{$.ID}}/print/{{.Name}}" target="_blank"
             style="flex:1;display:block;padding:9px 16px;color:#334155;text-decoration:none;font-size:13px">{{.Name}}{{if .External}} <span style="color:#94a3b8;font-size:11px">({{t $.Lang "внешняя"}})</span>{{end}}</a>
          <a href="/ui/{{lower (str $.Entity.Kind)}}/{{$.Entity.Name}}/{{$.ID}}/print/{{.Name}}/pdf" target="_blank"
             style="padding:9px 14px;color:#16a34a;text-decoration:none;font-size:12px;font-weight:600">PDF</a>
		  {{if .HasXLSX}}<a href="/ui/{{lower (str $.Entity.Kind)}}/{{$.Entity.Name}}/{{$.ID}}/print/{{.Name}}/xlsx"
		     style="padding:9px 14px;color:#15803d;text-decoration:none;font-size:12px;font-weight:600">Excel</a>{{end}}
        </div>
        {{end}}
        {{if .HasPrintProc}}
        <a href="/ui/{{lower (str .Entity.Kind)}}/{{.Entity.Name}}/{{.ID}}/print/_module" target="_blank"
           style="display:block;padding:9px 16px;color:#334155;text-decoration:none;font-size:13px;border-bottom:1px solid #f1f5f9">📋 {{t $.Lang "Печать (модуль)"}}</a>
        {{end}}
      </div>
    </div>
    {{end}}
    {{if .BasedOnActions}}
    <div style="position:relative;display:inline-block">
      <button type="button" class="btn btn-sm btn-secondary" data-ob-toggle-next>{{t $.Lang "Ввести на основании"}} ▾</button>
      <div style="display:none;position:absolute;top:100%;left:0;background:#fff;border:1px solid #e2e8f0;border-radius:8px;box-shadow:0 4px 16px rgba(0,0,0,.1);min-width:200px;z-index:50;margin-top:4px">
        {{range .BasedOnActions}}
        <a href="{{.URL}}&based_on_id={{$.ID}}"
           style="display:block;padding:9px 16px;color:#334155;text-decoration:none;font-size:13px;border-bottom:1px solid #f1f5f9">{{.Label}}</a>
        {{end}}
      </div>
    </div>
    {{end}}
    {{if .LegacyEntityUI}}
    {{if and .CanDelete (not (deleteHidden .Form))}}
    <form method="POST" action="/ui/{{lower (str .Entity.Kind)}}/{{.Entity.Name}}/{{.ID}}/delete"
          data-ob-confirm="{{if .IsAdmin}}Удалить запись навсегда?{{else}}Пометить запись на удаление?{{end}}" style="margin-left:auto">
      <button class="btn btn-danger btn-sm" type="submit">{{if .IsAdmin}}Удалить{{else}}Пометить на удаление{{end}}</button>
    </form>
    {{end}}
    {{else}}
    {{if and .CanDelete .IsAdmin (not (deleteHidden .Form))}}
    <form method="POST" action="/ui/{{lower (str .Entity.Kind)}}/{{.Entity.Name}}/{{.ID}}/delete"
          data-ob-confirm="{{t $.Lang "Удалить запись навсегда?"}}" style="margin-left:auto">
      <button class="btn btn-danger btn-sm" type="submit">{{t $.Lang "Удалить"}}</button>
    </form>
    {{end}}
    {{end}}
  {{end}}
  {{end}}{{/* end if not .IsProcessor */}}
  {{if and (or .IsNew .IsProcessor) (not .ProcessorWindow)}}{{template "form-header-commands" .}}{{end}}
</div>
{{end}}{{/* end if not .IsPopup */}}
{{if $dockedHeader}}</div>{{template "managed-form-notices" .}}{{end}}
{{if and .IsPopup (formHeaderButtons .Form)}}<div class="ob-popup-commands" style="display:flex;gap:8px;margin-bottom:16px;flex-wrap:wrap">{{template "form-header-commands" .}}</div>{{end}}
{{if and (not .IsNew) .Entity.Posting}}
{{if eq (index .Values "posted") "true"}}
<form id="form-unpost" method="POST" action="/ui/{{lower (str .Entity.Kind)}}/{{lower .Entity.Name}}/{{.ID}}/unpost"></form>
{{end}}
{{end}}

{{/* Движения регистров: свёрнутые «таблеточки» по каждому регистру с
     количеством строк. Симметрично page-form, чтобы пользователь видел
     результат проведения и в managed-форме. */}}
{{if and (not .IsNew) .DocMovements}}
<div style="margin-bottom:12px;display:flex;gap:6px;flex-wrap:wrap">
  {{range $regName, $rows := .DocMovements}}
  {{$columns := index $.DocMovementColumns $regName}}
  <details style="display:inline">
    <summary style="display:inline;cursor:pointer;font-size:12px;padding:4px 10px;background:#f0f4ff;color:#1a4a80;border-radius:4px;font-weight:600;list-style:none">
      {{or $columns.Title $regName}} ({{len $rows}}) ▾
    </summary>
    <div style="position:absolute;z-index:100;background:#fff;border:1px solid #e2e8f0;border-radius:8px;box-shadow:0 4px 16px rgba(0,0,0,.12);margin-top:4px;min-width:300px;max-height:300px;overflow:auto">
      <table class="list-tbl" style="font-size:12px;margin:0">
        <tr>{{if $columns.ShowLineNumber}}<th>№</th>{{end}}{{if $columns.ShowKind}}<th>Вид</th>{{end}}{{$first := index $rows 0}}{{range $k, $v := $first}}{{if and (ne $k "line_number") (ne $k "вид_движения")}}<th>{{$k}}</th>{{end}}{{end}}</tr>
        {{range $i, $row := $rows}}
        <tr>
          {{if $columns.ShowLineNumber}}<td>{{index $row "line_number"}}</td>{{end}}
          {{if $columns.ShowKind}}<td>{{$kind := index $row "вид_движения"}}{{if eq $kind "Приход"}}<span style="color:#16a34a">▲</span>{{else if eq $kind "Расход"}}<span style="color:#dc2626">▼</span>{{else}}{{$kind}}{{end}}</td>{{end}}
          {{range $k, $v := $row}}{{if and (ne $k "line_number") (ne $k "вид_движения")}}<td>{{if eq $k "period"}}{{fmtDate $v}}{{else}}{{$v}}{{end}}</td>{{end}}{{end}}
        </tr>
        {{end}}
      </table>
    </div>
  </details>
  {{end}}
</div>
{{end}}

<div class="card{{if .ObjectFormLayout}} ob-object-form-card{{end}}">
<form id="main-form"{{if and .Form .Form.AccentTabButtons (not .LegacyEntityUI)}} data-ob-accent-tab-buttons{{end}}{{if and .Form .Form.CompactLabels}} data-ob-compact-labels{{end}}{{with .WriteActionsReadOnly}} data-ob-managed-write-readonly="{{.}}"{{end}}{{if not .LegacyEntityUI}} class="ob-form-action-spacing"{{end}} method="POST" autocomplete="off"{{with .FormInstance}} data-ob-form-instance="{{.}}"{{end}}{{with .FormInstanceReloadScope}} data-ob-retain-instance="{{.}}"{{end}}{{if .ConcealContext}} data-ob-conceal-context="{{.ConcealContext}}" action="{{.ConcealAction}}"{{else if .ListFormAction}} action="{{.ListFormAction}}"{{end}} data-ob-grid-sync{{if enterSubmitsForm (index . "Form")}} data-ob-enter-submits="1"{{end}}{{formKeyboardAttrs (index . "Form")}} {{if .IsProcessor}}action="/ui/processor/{{lower .Processor.Name}}" enctype="multipart/form-data"{{end}}>
{{with .FormOpeningInstanceField}}<input type="hidden" name="{{.}}" value="{{$.FormInstance}}" data-ob-form-opening-instance>{{end}}
{{if and (not .IsNew) (index .Values "_version")}}<input type="hidden" name="_version" value="{{index .Values "_version"}}">{{end}}
{{with .CallFormBusinessProof}}<input type="hidden" name="_ob_call_business" value="{{.}}">{{end}}
{{if .IsPopup}}<input type="hidden" name="_popup" value="1">{{end}}
{{if .CopySourceID}}<input type="hidden" name="_copy_source_id" value="{{.CopySourceID}}">{{end}}
{{/* Иерархия: автоформа рисует is_folder/parent_id полями, управляемая — нет.
     При создании «📁 Группа» (?is_folder=true) и создании внутри группы (?parent_id)
     переносим признаки скрытыми полями, иначе Upsert пишет is_folder=false и элемент
     улетает в корень — восстанавливать их при создании неоткуда (#618). */}}
{{if .NewIsFolder}}<input type="hidden" name="is_folder" value="true">{{end}}
{{if .NewParentID}}<input type="hidden" name="parent_id" value="{{.NewParentID}}">{{end}}

{{$ctx := .}}
{{$commandBarElement := managedCommandBarElement .Form}}
{{$commandBarHidden := elHidden $ctx $commandBarElement}}
{{$commandBarReadOnly := elReadOnly $ctx $commandBarElement}}
{{if $commandBarElement}}{{$commandBarReadOnly = or $commandBarReadOnly (effectiveFormElementReadOnly .Form $commandBarElement)}}{{end}}
{{if and .FormCommands (not $commandBarHidden)}}
<div class="managed-command-bar"{{if $commandBarElement}} data-ob-el="{{$commandBarElement.Name}}" data-ob-el-path="{{elPath $ctx $commandBarElement}}"{{end}} style="display:flex;gap:6px;flex-wrap:wrap;margin:0 0 16px;padding-bottom:12px;border-bottom:1px solid #e2e8f0">
  {{range .FormCommands}}
  {{if not (and $ctx.IsProcessor (not $ctx.IsResultForm) (not $ctx.LegacyEntityUI) (ownFormCloseButton .Name (fieldTitleRU .Title .Name)))}}
  <button type="button" class="btn {{appFormButtonClass .Name (fieldTitleRU .Title .Name) false $ctx.LegacyEntityUI}}" style="margin:0" data-ob-fire-click="{{.Name}}"{{if $commandBarReadOnly}} disabled{{end}}>{{fieldTitleRU .Title .Name}}</button>
  {{end}}
  {{end}}
</div>
{{end}}
{{range .Form.Elements}}
  {{template "managed-element" (dict "El" . "Ctx" $ctx)}}
{{end}}

<div{{if .ObjectFormLayout}} class="ob-object-form-footer"{{end}} data-ob-managed-footer style="margin-top:16px;display:flex;gap:8px;justify-content:flex-end;align-items:center;flex-wrap:wrap">
  {{if .IsPopup}}
  {{if .CanWrite}}<button class="btn btn-primary" type="button" data-ob-form-close="save_and_select" data-ob-close-reason="ok"{{template "managed-write-action" .WriteActionsReadOnly}} title="Ctrl+S" aria-keyshortcuts="Control+S">{{t $.Lang "Записать и выбрать"}}</button>{{end}}
  <a href="#" data-ob-ref-cancel class="btn btn-cancel">Отмена</a>
  {{else if .IsProcessor}}
  {{$page := .}}
  {{range formFooterButtons .Form}}{{template "managed-element" (dict "El" . "Ctx" $page "FooterPass" true)}}{{end}}
  {{if or (formActionVisible .Form "cancel") (and (not .IsResultForm) (not .LegacyEntityUI) (hasOwnFormCloseButton .Form))}}
  <a href="/ui/" data-ob-close-tab data-ob-close-reason="close" class="btn btn-cancel"{{if not .LegacyEntityUI}} data-ob-form-footer-close{{end}}>{{if .LegacyEntityUI}}Отмена{{else}}{{t $.Lang "Закрыть"}}{{end}}</a>
  {{end}}
  {{else}}
  {{if and .CanWrite (formActionVisible .Form "save")}}<button class="btn {{if .LegacyEntityUI}}btn-secondary{{else}}btn-primary{{end}}" type="submit" name="_action" value="" form="main-form"{{template "managed-write-action" .WriteActionsReadOnly}} title="Ctrl+S" aria-keyshortcuts="Control+S">{{t $.Lang "Записать"}}</button>{{end}}
  {{if and .CanWrite (not .HideFooterOK) (formActionVisible .Form "ok")}}<button class="btn btn-primary" type="button" data-ob-form-close="{{if and .Entity.Posting .CanPost .Form.OKPosts (ne (index .Values "deletion_mark") "true")}}post{{else}}save{{end}}" data-ob-close-reason="ok"{{template "managed-write-action" .WriteActionsReadOnly}} data-ob-close-href="{{.ListReturnURL}}">{{t $.Lang "ОК"}}</button>{{else if and .ShowDisabledOK (not .HideFooterOK)}}<button class="btn btn-primary" type="button" disabled>{{t $.Lang "ОК"}}</button>{{end}}
  {{if and (not .HideFooterClose) (formActionVisible .Form "close")}}<button class="btn btn-cancel" type="button" data-ob-form-close="{{if .DiscardOnClose}}discard{{end}}" data-ob-close-reason="close" data-ob-close-href="{{.ListReturnURL}}">{{t $.Lang "Закрыть"}}</button>{{end}}
  {{end}}
</div>
</form>
{{if and .ObjectFormLayout (formActionVisible .Form "attachments")}}{{template "ob-attachments" .}}{{end}}
</div>

{{/* ── Рантайм событий managed-формы (план 37, этап 8) ──────────────────
     Статический код живёт в /static/managed.js; ниже только JSON bootstrap. */}}
{{/* navigationFormChanged и navigationDirty — сообщения отмены перехода
     ОткрытьФорму (#1557). Текст приходит отсюда, а не лежит строкой в
     managed.js: иначе он оставался бы русским во всех языках интерфейса. */}}
{{$closeMessages := (dict
  "controllerUnavailable" (t $.Lang "Проверка закрытия недоступна. Форма оставлена открытой.")
  "invalidResponse" (t $.Lang "Сервер вернул некорректный ответ при проверке закрытия.")
  "correlationMismatch" (t $.Lang "Ответ закрытия не совпал с запросом. Форма оставлена открытой.")
  "formChanged" (t $.Lang "Форма изменилась во время проверки закрытия. Повторите закрытие.")
  "timeout" (t $.Lang "Превышено время проверки закрытия")
  "network" (t $.Lang "Сетевая ошибка при закрытии")
  "operationPending" (t $.Lang "Команда формы ещё выполняется. Дождитесь её завершения.")
  "navigationFormChanged" (t $.Lang "Форма изменилась во время выполнения команды — переход не выполнен")
  "navigationDirty" (t $.Lang "Форма содержит несохранённые изменения — переход не выполнен")
  "closePending" (t $.Lang "Сначала завершите или восстановите проверку закрытия формы.")
  "reloadRequired" (t $.Lang "Результат уже сохранён. Скопируйте текущие правки и перезагрузите форму перед продолжением.")
  "unknownResult" (t $.Lang "Исход операции неизвестен. Проверьте данные в отдельной вкладке и перезагрузите форму; повторная запись заблокирована.")
  "dirtyTitle" (t $.Lang "Данные были изменены.")
  "dirtyQuestion" (t $.Lang "Сохранить изменения?")
  "processorQuestion" (t $.Lang "Закрыть без сохранения?")
  "processorDiscard" (t $.Lang "Закрыть")
  "yes" (t $.Lang "Да")
  "no" (t $.Lang "Нет")
  "cancel" (t $.Lang "Отмена")
)}}
{{if .IsProcessor}}
<script type="application/json" id="ob-managed-config">{{jsJSON (dict
  "kind" "processor"
  "entity" .Processor.Name
  "url" (printf "/ui/processor/%s/form-event%s" (lower .Processor.Name) (or .ResultQuery ""))
  "resultForm" .IsResultForm
  "closeUrl" (printf "/ui/processor/%s/form-close-intent%s" (lower .Processor.Name) (or .ResultQuery ""))
  "closeTimeoutMs" .FormCloseTimeoutMS
  "closeEpoch" .FormCloseEpoch
  "closeClientId" .FormCloseClientID
  "closeSchema" .FormCloseSchema
  "closeServerNowMs" .FormCloseServerNowMS
  "closeMessages" $closeMessages
  "handlerCloseConfirmation" (eq .Form.CloseConfirmation "handler")
  "initialDirty" .InitialDirty
  "docId" ""
  "autoOpen" (hasFormHandler .Form "ПриОткрытии")
  "notify" (hasFormHandler .Form "ОбработкаОповещения")
  "serviceFields" (processorServiceFieldNames .Processor)
  "formAttrs" .ProcessorCarryAttrs
  "formAttrValues" .ProcessorCarryValues
)}}</script>
{{else}}
<script type="application/json" id="ob-managed-config">{{jsJSON (dict
  "kind" (lower (str .Entity.Kind))
  "entity" .Entity.Name
  "url" (printf "/ui/%s/%s/form-event" (lower (str .Entity.Kind)) .Entity.Name)
  "closeUrl" (printf "/ui/%s/%s/form-close-intent" (lower (str .Entity.Kind)) .Entity.Name)
  "closeTimeoutMs" .FormCloseTimeoutMS
  "closeEpoch" .FormCloseEpoch
  "closeClientId" .FormCloseClientID
  "closeSchema" .FormCloseSchema
  "closeServerNowMs" .FormCloseServerNowMS
  "closeMessages" $closeMessages
  "handlerCloseConfirmation" (eq .Form.CloseConfirmation "handler")
  "initialDirty" .InitialDirty
  "docId" .ID
  "autoOpen" (hasFormHandler .Form "ПриОткрытии")
  "notify" (hasFormHandler .Form "ОбработкаОповещения")
  "beforePost" (and .Entity.Posting (hasFormHandler .Form "ПередПроведением"))
  "enableFlagsOnSave" .Form.EnableFlagsOnSave
  "savePromptOK" (t $.Lang "ОК")
  "formAttrs" (formAttrNames .Form .Entity)
  "formAttrValues" (formAttrValues .Form .Entity .Values)
  "serviceFields" (entityFormServiceFieldNames .Entity .Form)
)}}</script>
{{end}}
<script type="application/json" id="ob-managed-tp-ref-opts">{{jsJSON .TPRefOptions}}</script>
<script type="application/json" id="ob-managed-tp-ref-choices">{{jsJSON .TPRefChoices}}</script>
<script type="application/json" id="ob-managed-tp-enum-labels">{{jsJSON .TPEnumLabels}}</script>
<script type="application/json" id="ob-managed-tp-enum-order">{{jsJSON .TPEnumOrder}}</script>
{{if .WorkbookPickerID}}<script src="/static/tabular.js"></script>{{end}}


{{if hasGridTP .Form}}
<script src="/vendor/slickgrid/slick.core.js"></script>
<script src="/vendor/slickgrid/slick.interactions.js"></script>
<script src="/vendor/slickgrid/slick.grid.js"></script>
<script src="/vendor/slickgrid/slick.dataview.js"></script>
<script src="/vendor/slickgrid/slick.editors.js"></script>
<script src="/vendor/slickgrid/slick.formatters.js"></script>
<script src="/static/managed.js"></script>
{{else}}
<script src="/static/managed.js"></script>
{{end}}

{{if not .LegacyEntityUI}}<script src="/static/managed-table-paper.js"></script>{{end}}

{{if hasAudioPlayer .Form}}<script src="/static/audio.js"></script>{{end}}

{{if hasCodeField .Form}}
{{/* Редактор кода для kind: ПолеКода. Monaco уже встроен в бинарь (его же
     использует конфигуратор), поэтому внешних загрузок нет — важно для
     офлайн-инсталляций и строгих CSP. Воркеру нужен явный baseUrl, иначе
     AMD-загрузчик не найдёт workerMain.js. */}}
<script>
window.MonacoEnvironment = window.MonacoEnvironment || { getWorkerUrl: function () {
  return 'data:text/javascript;charset=utf-8,' + encodeURIComponent(
    "self.MonacoEnvironment={baseUrl:'" + location.origin + "/vendor/monaco/'};" +
    "importScripts('" + location.origin + "/vendor/monaco/vs/base/worker/workerMain.js');");
}};
</script>
<script src="/vendor/monaco/vs/loader.js" onerror="window._monacoLoadErr=1"></script>
{{end}}

{{/* Вложения к записи (issue #152) — тот же UI, что и в авто-форме.
     actions.attachments.visible:false (план 181C, #1621) скрывает блок только
     этой managed-формы; attachment endpoint не меняется. */}}
{{if and (not .ObjectFormLayout) (formActionVisible .Form "attachments")}}{{template "ob-attachments" .}}{{end}}

{{template "form-shared-js" .}}

{{/* Стиль активной вкладки. Inline-style на кнопке управляет базовым
     видом, а .active переопределяет цвет/border (выше по специфичности
     не получается без !important — поэтому используем именно класс). */}}
<style>
.ob-managed-tabs-grow>.managed-tab-headers{flex-wrap:wrap}
.managed-tabs-fill{display:flex;flex-direction:column}
.managed-tabs-fill>.managed-tab-headers{flex:0 0 auto}
.managed-tabs-fill>.managed-tab-content{flex:1 1 auto;min-height:0;overflow-y:auto}
.managed-tab-btn{padding:8px 14px;border:none;background:none;cursor:pointer;font-size:13px;color:#64748b;border-bottom:2px solid transparent;margin-bottom:-2px;font-family:inherit}
.managed-tab-btn:not(:disabled):hover{color:#1a4a80;background:#f5f8ff}
.managed-tab-btn:disabled{opacity:.5;cursor:default}
/* text_bold у поля формы: жирное значение (ввод, список, надпись), подпись обычная. */
.ob-text-bold input,.ob-text-bold textarea,.ob-text-bold select,.form-decoration.ob-text-bold{font-weight:700}
.managed-tab-btn.active{color:var(--ob-tab-color,#1a4a80);border-bottom-color:var(--ob-tab-color,#1a4a80);font-weight:600}
{{if .FormTabContrast}}
/* Общая палитра и выделение активной закладки по настройке базы. */
#main-form .managed-tab-headers {
  --ob-form-tab-label:#163b65;
  --ob-form-tab-bg:#f5f8fc;
  --ob-form-tab-active-label:#102f54;
  --ob-form-tab-hover:#eaf2fc;
  --ob-form-tab-active-bg:#d5e6fb;
  --ob-form-tab-indicator:#1a4a80;
}
@media (prefers-color-scheme:dark) {
  body:not([data-theme="light"]) #main-form .managed-tab-headers {
    --ob-form-tab-label:#cbdff6;
    --ob-form-tab-bg:#172638;
    --ob-form-tab-active-label:#f5faff;
    --ob-form-tab-hover:#203752;
    --ob-form-tab-active-bg:#25466c;
    --ob-form-tab-indicator:#8fbfff;
  }
  body:not([data-theme="light"]) #main-form .managed-tab-btn {
    --ob-form-tab-themed-label:var(--ob-tab-label-dark);
  }
}
body[data-theme="dark"] #main-form .managed-tab-btn {
  --ob-form-tab-themed-label:var(--ob-tab-label-dark);
}
body[data-theme="dark"] #main-form .managed-tab-headers {
  --ob-form-tab-label:#cbdff6;
  --ob-form-tab-bg:#172638;
  --ob-form-tab-active-label:#f5faff;
  --ob-form-tab-hover:#203752;
  --ob-form-tab-active-bg:#25466c;
  --ob-form-tab-indicator:#8fbfff;
}
#main-form .managed-tab-headers > .managed-tab-btn {
  --ob-form-tab-themed-label:var(--ob-tab-label-light);
  color:var(--ob-form-tab-themed-label,var(--ob-form-tab-label)) !important;
  font-weight:700;
  background:var(--ob-form-tab-bg);
  border-radius:6px 6px 0 0;
}
#main-form .managed-tab-headers > .managed-tab-btn:not(.active):not(:disabled):hover {
  background:var(--ob-form-tab-hover);
}
#main-form .managed-tab-headers > .managed-tab-btn.active {
  color:var(--ob-form-tab-themed-label,var(--ob-form-tab-active-label)) !important;
  background:var(--ob-form-tab-active-bg);
  border-bottom-color:var(--ob-form-tab-indicator);
}
#main-form .managed-tab-headers > .managed-tab-btn:focus-visible {
  outline:2px solid var(--ob-form-tab-indicator);
  outline-offset:-3px;
}
{{end}}
/* Мобильная адаптация управляемых форм (этап 45): заголовки вкладок скроллятся
   по горизонтали, поля в одну колонку. ТЧ по умолчанию рендерятся SlickGrid'ом
   (.ob-grid) — у него собственный горизонтальный скролл; .tp-table (режим
   NoGrid и виртуальные ТЧ) скроллятся общим правилом main table из tplHead. */
@media (max-width:820px){
  .managed-tab-headers{overflow-x:auto;flex-wrap:nowrap;-webkit-overflow-scrolling:touch}
  .managed-tab-btn{white-space:nowrap}
  .form-group-box{padding:10px 12px}
  .ob-grid{max-width:100%}
}
</style>

{{/* Запоминание активной вкладки живёт в /static/managed.js. */}}

</main>
</body></html>
{{end}}
`

// collectFormHeaderElements обходит дерево формы и собирает элементы строки
// команд документа (metadata.FormHeaderPlaced), отобранные keep, в порядке
// объявления; у кнопки табличной части запоминается таблица-владелец.
func collectFormHeaderElements(form *metadata.FormModule, keep func(*metadata.FormElement) bool) []managedHeaderButton {
	var out []managedHeaderButton
	walkBrowserFormElements(form, func(visit browserFormElementVisit) {
		el := visit.element
		if metadata.FormHeaderPlaced(el) && keep(el) {
			out = append(out, managedHeaderButton{Element: el, Table: visit.parentTablePart})
		}
	})
	return out
}
