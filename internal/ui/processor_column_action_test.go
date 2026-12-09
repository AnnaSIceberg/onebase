package ui

import (
	"testing"

	"github.com/ivantit66/onebase/internal/metadata"
)

func TestProcessorColumnActionHonorsReadOnlyContainers(t *testing.T) {
	column := &metadata.FormElement{
		Name: "Допуск", Kind: metadata.FormElementColumn, ReadOnly: true,
		Handlers: map[metadata.FormEventType]string{
			metadata.FormEventOnChoice: "Выбрать",
			metadata.FormEventOnAnswer: "Подтвердить",
			metadata.FormEventOnChange: "Изменить",
		},
	}
	table := &metadata.FormElement{Kind: metadata.FormElementTablePart, Name: "Мастера", Children: []*metadata.FormElement{column}}
	form := &metadata.FormModule{Elements: []*metadata.FormElement{table}}

	if _, _, _, err := resolveBrowserFormEvent(form, column.Name, "Выбор", true); err == nil {
		t.Fatal("обычная нередактируемая колонка приняла Выбор")
	}
	column.ChoiceAction = true
	for _, event := range []string{"Выбор", "Ответ"} {
		if _, _, _, err := resolveBrowserFormEvent(form, column.Name, event, true); err != nil {
			t.Fatalf("команда колонки обработки: %s: %v", event, err)
		}
	}
	if _, _, _, err := resolveBrowserFormEvent(form, column.Name, "ПриИзменении", true); err == nil {
		t.Fatal("команда разблокировала изменение значения")
	}
	table.ReadOnly = true
	if _, _, _, err := resolveBrowserFormEvent(form, column.Name, "Выбор", true); err == nil {
		t.Fatal("команда обошла запрет родительской таблицы")
	}
}
