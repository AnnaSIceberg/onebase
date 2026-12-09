package configcheck

import (
	"fmt"
	"strings"

	"github.com/ivantit66/onebase/internal/dsl/ast"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/project"
)

// CheckFormVirtualColumns проверяет объявления виртуальных колонок табличной
// части (#845).
//
// Это ошибки, а не предупреждения. Виртуальная колонка живёт только на форме:
// неверный путь не ломает ни запись, ни схему — колонка просто не появится или
// окажется пустой. Молчащая форма хуже красной проверки: искать, почему колонка
// пуста, пришлось бы в браузере (тот же вывод, что и в #830).
func CheckFormVirtualColumns(proj *project.Project) []Issue {
	var issues []Issue
	byName := make(map[string]*metadata.Entity, len(proj.Entities))
	for _, ent := range proj.Entities {
		byName[strings.ToLower(ent.Name)] = ent
	}

	infoRegs := make(map[string]bool, len(proj.InfoRegisters))
	for _, register := range proj.InfoRegisters {
		infoRegs[strings.ToLower(register.Name)] = true
	}

	for _, ent := range proj.Entities {
		for _, form := range ent.Forms {
			label := formFileLabel(ent, form)
			formSeen := make(map[string]formVirtualColumnUse)
			walkFormElements(form.Elements, func(el *metadata.FormElement) {
				if len(el.VirtualColumns) == 0 && el.VirtualColumnsProc == "" && len(el.VirtualColumnsSourceRead) == 0 {
					return
				}
				add := func(msg, fix string) {
					issues = append(issues, Issue{
						File:         label,
						Object:       ent.Name,
						Kind:         "Управляемая форма",
						Code:         "form.virtual-column",
						Message:      fmt.Sprintf("элемент %q: %s", formElementName(el), msg),
						SuggestedFix: fix,
					})
				}
				tp := virtualColumnTablePart(ent, el)
				if tp == nil {
					add("virtual_columns объявлены не на табличной части",
						"перенесите ключ на элемент kind: ТабличнаяЧасть этой сущности")
					return
				}
				if el.VirtualColumnsProc != "" {
					checkVirtualColumnProcedure(add, form, el)
				} else if len(el.VirtualColumnsSourceRead) > 0 {
					add("virtual_columns_source_read задан без virtual_columns_proc", "укажите функцию вычисления колонок")
				}
				for role, registers := range el.VirtualColumnsSourceRead {
					for _, register := range registers {
						if !infoRegs[strings.ToLower(register)] {
							add(fmt.Sprintf("virtual_columns_source_read для роли %q: неизвестный регистр сведений %q", role, register),
								"укажите имя регистра сведений из конфигурации")
						}
					}
				}
				seen := make(map[string]bool, len(el.VirtualColumns))
				for _, vc := range el.VirtualColumns {
					checkVirtualColumn(add, byName, *tp, vc, seen, el.VirtualColumnsProc != "")
					checkVirtualColumnAcrossViews(add, formSeen, *tp, el, vc)
				}
			})
		}
	}
	return issues
}

func checkVirtualColumnProcedure(add func(msg, fix string), form *metadata.FormModule, el *metadata.FormElement) {
	hasComputed := false
	for _, column := range el.VirtualColumns {
		if column.DataPath == "" {
			hasComputed = true
			break
		}
	}
	if !hasComputed {
		add("virtual_columns_proc задан без вычисляемых колонок", "объявите колонки без data_path")
	}
	program, _ := form.ProgramAST.(*ast.Program)
	if program != nil {
		for _, p := range program.Procedures {
			if strings.EqualFold(p.Name.Literal, el.VirtualColumnsProc) && len(p.Params) == 0 && !p.Export {
				return
			}
		}
	}
	add(fmt.Sprintf("функция вычисляемых колонок %q не найдена или имеет параметры/Экспорт", el.VirtualColumnsProc),
		"объявите локальную функцию без параметров в модуле формы")
}

type formVirtualColumnUse struct {
	element *metadata.FormElement
	name    string
	path    string
}

// checkVirtualColumnAcrossViews keeps the row-map contract unambiguous when
// the same table part is placed on a form more than once. Presentation details
// may differ per view, but one row key cannot represent two different paths.
func checkVirtualColumnAcrossViews(
	add func(msg, fix string),
	seen map[string]formVirtualColumnUse,
	tp metadata.TablePart,
	el *metadata.FormElement,
	vc metadata.FormVirtualColumn,
) {
	exactName := vc.Name
	name := strings.TrimSpace(exactName)
	if name == "" || metadata.IsReservedFormVirtualColumnName(name) {
		return
	}
	var path string
	if vc.DataPath == "" && el.VirtualColumnsProc != "" {
		path = strings.ToLower(el.VirtualColumnsProc)
	} else {
		refName, ok := vc.RefFieldName()
		if !ok {
			return
		}
		targetName, _ := vc.TargetFieldName()
		path = strings.ToLower(refName) + "\x00" + strings.ToLower(targetName)
	}
	key := strings.ToLower(strings.TrimSpace(tp.Name)) + "\x00" + strings.ToLower(name)
	previous, exists := seen[key]
	if !exists {
		seen[key] = formVirtualColumnUse{element: el, name: exactName, path: path}
		return
	}
	if previous.element == el || (previous.name == exactName && previous.path == path) {
		return
	}
	add(fmt.Sprintf("виртуальная колонка %q конфликтует с объявлением элемента %q для той же табличной части", name, formElementName(previous.element)),
		"используйте одинаковые name и data_path во всех представлениях табличной части либо задайте разные имена колонок")
}

func checkVirtualColumn(
	add func(msg, fix string),
	entities map[string]*metadata.Entity,
	tp metadata.TablePart,
	vc metadata.FormVirtualColumn,
	seen map[string]bool,
	computed bool,
) {
	name := strings.TrimSpace(vc.Name)
	if name == "" {
		add("виртуальная колонка без name", "задайте name — по нему колонка адресуется внутри формы")
		return
	}
	if metadata.IsReservedFormVirtualColumnName(name) {
		add(fmt.Sprintf("виртуальная колонка %q использует служебное имя", name),
			"выберите имя, которое не занято служебными данными строки формы")
		return
	}
	if vc.Name != name || !metadata.ValidIdent(name) {
		add(fmt.Sprintf("виртуальная колонка %q не является идентификатором", vc.Name),
			"используйте буквы, цифры и _ без пробелов; первый символ — буква или _")
		return
	}
	// Имя колонки не должно совпадать с реквизитом ТЧ: одноимённая виртуальная
	// колонка перекрыла бы хранимое значение в той же строке — на форме одно, в
	// базе другое.
	for _, f := range tp.Fields {
		if strings.EqualFold(f.Name, name) {
			add(fmt.Sprintf("виртуальная колонка %q совпадает с реквизитом табличной части", name),
				"дайте колонке другое имя: одноимённая перекрыла бы хранимое значение")
			return
		}
	}
	if seen[strings.ToLower(name)] {
		add(fmt.Sprintf("виртуальная колонка %q объявлена дважды", name), "оставьте одно объявление")
		return
	}
	seen[strings.ToLower(name)] = true

	if computed && vc.DataPath == "" {
		return
	}
	refName, ok := vc.RefFieldName()
	if !ok {
		add(fmt.Sprintf("колонка %q: data_path %q не является путём из двух сегментов", name, vc.DataPath),
			"формат пути — «<ссылочный реквизит строки>.<реквизит целевого объекта>», например Клиент.Код")
		return
	}
	targetName, _ := vc.TargetFieldName()

	var refField *metadata.Field
	for i := range tp.Fields {
		if strings.EqualFold(tp.Fields[i].Name, refName) {
			refField = &tp.Fields[i]
			break
		}
	}
	if refField == nil {
		add(fmt.Sprintf("колонка %q: в табличной части нет реквизита %q", name, refName),
			"первый сегмент пути — реквизит ЭТОЙ табличной части")
		return
	}
	if refField.RefEntity == "" {
		add(fmt.Sprintf("колонка %q: реквизит %q не ссылочный (%s)", name, refName, refField.Type),
			"разворачивать по точке можно только ссылку на справочник или документ")
		return
	}
	target := entities[strings.ToLower(refField.RefEntity)]
	if target == nil {
		// Сама по себе неизвестная сущность в ссылке — забота CheckCrossRefs;
		// здесь просто нечего проверять дальше.
		return
	}
	for _, f := range target.Fields {
		if strings.EqualFold(f.Name, targetName) {
			return
		}
	}
	// Номер документа в fields: не объявлен — его синтезирует блок numerator,
	// но в строке он есть и показать его законно.
	if target.Kind == metadata.KindDocument && strings.EqualFold(targetName, "Номер") {
		return
	}
	add(fmt.Sprintf("колонка %q: у %s нет реквизита %q", name, refField.RefEntity, targetName),
		"второй сегмент пути — реквизит шапки целевого объекта")
}

// virtualColumnTablePart находит табличную часть, к которой относится элемент:
// ключ table_part или data_path «Объект.<ТЧ>». Возвращает nil, если элемент —
// не табличная часть сущности (например таблица значений формы).
func virtualColumnTablePart(ent *metadata.Entity, el *metadata.FormElement) *metadata.TablePart {
	if ent == nil || el == nil || el.Kind != metadata.FormElementTablePart {
		return nil
	}
	name := strings.TrimSpace(el.TablePart)
	if name == "" {
		if parts := strings.Split(el.DataPath, "."); len(parts) == 2 &&
			strings.EqualFold(strings.TrimSpace(parts[0]), "Объект") {
			name = strings.TrimSpace(parts[1])
		}
	}
	if name == "" {
		return nil
	}
	for i := range ent.TableParts {
		if strings.EqualFold(ent.TableParts[i].Name, name) {
			return &ent.TableParts[i]
		}
	}
	return nil
}
