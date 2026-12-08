package ui

import (
	"net/url"
	"strings"
	"testing"

	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/processor"
)

// ПриСменеСтраницы: набор страниц шлёт событие с именем открытой страницы,
// обработчик получает его в ТекущаяСтраница. Имя приходит из браузера —
// принимается только страница того же набора.

const pageChangeProgram = `
Процедура ПанельПриСменеСтраницы()
	Сообщить("Страница: " + ТекущаяСтраница);
КонецПроцедуры
`

func pageChangeElements() []*metadata.FormElement {
	return []*metadata.FormElement{
		{
			Kind: metadata.FormElementPages,
			Name: "Панель",
			Handlers: map[metadata.FormEventType]string{
				metadata.FormEventOnPageChange: "ПанельПриСменеСтраницы",
			},
			Children: []*metadata.FormElement{
				{Kind: metadata.FormElementPage, Name: "СтрПервая"},
				{Kind: metadata.FormElementPage, Name: "СтрДеньги"},
			},
		},
	}
}

func pageChangeBody(page string) url.Values {
	body := url.Values{}
	body.Set("_element", "Панель")
	body.Set("_event", string(metadata.FormEventOnPageChange))
	body.Set("_page", page)
	return body
}

func TestPageChange_HandlerReceivesCurrentPage(t *testing.T) {
	srv, ent := setupManagedEventsServer(t, pageChangeProgram, nil, pageChangeElements())
	rec := executeFormEvent(t, srv, ent, pageChangeBody("СтрДеньги"))
	resp := decodeFormEventResponse(t, rec.Body.Bytes())
	if !resp.OK {
		t.Fatalf("ok=false, error=%q", resp.Error)
	}
	if !strings.Contains(strings.Join(resp.Messages, "\n"), "Страница: СтрДеньги") {
		t.Fatalf("обработчик не получил ТекущаяСтраница: %v", resp.Messages)
	}
}

func TestPageChange_ForeignPageFailsClosed(t *testing.T) {
	srv, ent := setupManagedEventsServer(t, pageChangeProgram, nil, pageChangeElements())
	for _, page := range []string{"", "Панель", "ВыдуманнаяСтраница"} {
		rec := executeFormEvent(t, srv, ent, pageChangeBody(page))
		resp := decodeFormEventResponse(t, rec.Body.Bytes())
		if resp.OK {
			t.Fatalf("страница %q не из набора, а событие принято: %v", page, resp.Messages)
		}
		if !strings.Contains(resp.Error, "не входит в набор страниц") {
			t.Fatalf("страница %q: error=%q", page, resp.Error)
		}
	}
}

func TestPageChange_PageItselfDoesNotSend(t *testing.T) {
	elements := pageChangeElements()
	elements[0].Children[1].Handlers = map[metadata.FormEventType]string{
		metadata.FormEventOnPageChange: "ПанельПриСменеСтраницы",
	}
	srv, ent := setupManagedEventsServer(t, pageChangeProgram, nil, elements)
	body := pageChangeBody("СтрДеньги")
	body.Set("_element", "СтрДеньги")
	rec := executeFormEvent(t, srv, ent, body)
	resp := decodeFormEventResponse(t, rec.Body.Bytes())
	if resp.OK {
		t.Fatalf("страница сама отправила ПриСменеСтраницы: %v", resp.Messages)
	}
}

func TestPageChange_ProcessorForm(t *testing.T) {
	form := processorExecutionForm(pageChangeElements()...)
	form.ProgramAST = mustParse(t, pageChangeProgram)
	proc := &processor.Processor{Name: "СменаСтраницыОбработки", Forms: []*metadata.FormModule{form}}
	srv, _ := newProcessorFormEventExecutionServer(t, proc, nil)

	body := processorClickBody("Панель")
	body.Set("_event", string(metadata.FormEventOnPageChange))
	body.Set("_page", "СтрПервая")
	rec := postProcessorFormEventExecution(t, srv, proc.Name,
		"application/x-www-form-urlencoded; charset=utf-8", strings.NewReader(body.Encode()))
	resp := decodeFormEventResponse(t, rec.Body.Bytes())
	if !resp.OK {
		t.Fatalf("ok=false, error=%q", resp.Error)
	}
	if !strings.Contains(strings.Join(resp.Messages, "\n"), "Страница: СтрПервая") {
		t.Fatalf("обработчик формы обработки не получил ТекущаяСтраница: %v", resp.Messages)
	}

	body.Set("_page", "Чужая")
	rec = postProcessorFormEventExecution(t, srv, proc.Name,
		"application/x-www-form-urlencoded; charset=utf-8", strings.NewReader(body.Encode()))
	resp = decodeFormEventResponse(t, rec.Body.Bytes())
	if resp.OK || !strings.Contains(resp.Error, "не входит в набор страниц") {
		t.Fatalf("чужая страница в форме обработки: ok=%v error=%q", resp.OK, resp.Error)
	}
}

func TestActivateFormPageFromManagedEvents(t *testing.T) {
	const program = `
Процедура ПослеЗагрузки()
	ОткрытьСтраницуФормы("СтрДеньги");
КонецПроцедуры
Процедура Перейти()
	ActivateFormPage("СтрПервая");
КонецПроцедуры
Процедура Чужая()
	ОткрытьСтраницуФормы("ЧужаяСтраница");
КонецПроцедуры
`
	elements := append(pageChangeElements(),
		&metadata.FormElement{
			Kind: metadata.FormElementGroupBox, Name: "Открытие",
			Handlers: map[metadata.FormEventType]string{metadata.FormEventAfterOpen: "ПослеЗагрузки"},
		},
		&metadata.FormElement{
			Kind: metadata.FormElementButton, Name: "Возврат",
			Handlers: map[metadata.FormEventType]string{metadata.FormEventOnClick: "Перейти"},
		},
		&metadata.FormElement{
			Kind: metadata.FormElementButton, Name: "ЧужойПереход",
			Handlers: map[metadata.FormEventType]string{metadata.FormEventOnClick: "Чужая"},
		},
	)
	srv, ent := setupManagedEventsServer(t, program, nil, elements)
	for _, tc := range []struct{ element, event, page string }{
		{"Открытие", "ПослеОткрытия", "СтрДеньги"},
		{"Возврат", "Нажатие", "СтрПервая"},
		{"ЧужойПереход", "Нажатие", ""},
	} {
		t.Run(tc.element, func(t *testing.T) {
			body := url.Values{"_element": {tc.element}, "_event": {tc.event}}
			rec := executeFormEvent(t, srv, ent, body)
			resp := decodeFormEventResponse(t, rec.Body.Bytes())
			if resp.OK != (tc.page != "") || resp.ActivePage != tc.page {
				t.Fatalf("ok=%v page=%q error=%q, want page %q", resp.OK, resp.ActivePage, resp.Error, tc.page)
			}
		})
	}
}

func TestFocusFormElementFromManagedEvent(t *testing.T) {
	const program = `
Процедура Выбор()
	УстановитьФокусФормы("Сумма", "Количество");
КонецПроцедуры
Процедура Ячейка()
	УстановитьФокусФормы("Состав", "Категория", 2);
КонецПроцедуры
Процедура ОшибкаСтроки()
	FocusFormElement("Состав", "Категория", 1.5);
КонецПроцедуры
Процедура ОшибкаКолонки()
	FocusFormElement("Состав", "Сумма", 2);
КонецПроцедуры
Процедура ОшибкаФокуса()
	FocusFormElement("ЧужоеПоле");
КонецПроцедуры
`
	elements := []*metadata.FormElement{
		{Kind: metadata.FormElementField, Name: "Сумма"},
		{Kind: metadata.FormElementField, Name: "Количество"},
		{Kind: metadata.FormElementButton, Name: "Выбор", Handlers: map[metadata.FormEventType]string{metadata.FormEventOnClick: "Выбор"}},
		{Kind: metadata.FormElementButton, Name: "Ошибка", Handlers: map[metadata.FormEventType]string{metadata.FormEventOnClick: "ОшибкаФокуса"}},
		{Kind: metadata.FormElementButton, Name: "Ячейка", Handlers: map[metadata.FormEventType]string{metadata.FormEventOnClick: "Ячейка"}},
		{Kind: metadata.FormElementButton, Name: "ОшибкаСтроки", Handlers: map[metadata.FormEventType]string{metadata.FormEventOnClick: "ОшибкаСтроки"}},
		{Kind: metadata.FormElementButton, Name: "ОшибкаКолонки", Handlers: map[metadata.FormEventType]string{metadata.FormEventOnClick: "ОшибкаКолонки"}},
		{Kind: metadata.FormElementTablePart, Name: "Состав", Children: []*metadata.FormElement{
			{Kind: metadata.FormElementColumn, Name: "КолКатегория", DataPath: "Объект.Строки.Категория"},
		}},
	}
	srv, ent := setupManagedEventsServer(t, program, nil, elements)
	rec := executeFormEvent(t, srv, ent, url.Values{"_element": {"Выбор"}, "_event": {"Нажатие"}})
	resp := decodeFormEventResponse(t, rec.Body.Bytes())
	if !resp.OK || strings.Join(resp.FocusElements, ",") != "Сумма,Количество" {
		t.Fatalf("порядок фокуса: %v, ошибка %q", resp.FocusElements, resp.Error)
	}

	rec = executeFormEvent(t, srv, ent, url.Values{"_element": {"Ошибка"}, "_event": {"Нажатие"}})
	resp = decodeFormEventResponse(t, rec.Body.Bytes())
	if resp.OK || len(resp.FocusElements) != 0 || !strings.Contains(resp.Error, "ЧужоеПоле") {
		t.Fatalf("чужой элемент: ok=%v focus=%v error=%q", resp.OK, resp.FocusElements, resp.Error)
	}

	rec = executeFormEvent(t, srv, ent, url.Values{"_element": {"Ячейка"}, "_event": {"Нажатие"}})
	resp = decodeFormEventResponse(t, rec.Body.Bytes())
	want := formCellFocus{Table: "Состав", Column: "Категория", Row: 2}
	if !resp.OK || resp.FocusCell == nil || *resp.FocusCell != want || len(resp.FocusElements) != 0 {
		t.Fatalf("фокус ячейки: %+v, ошибка %q", resp.FocusCell, resp.Error)
	}
	for element, reason := range map[string]string{"ОшибкаСтроки": "номер строки", "ОшибкаКолонки": "Сумма"} {
		t.Run(element, func(t *testing.T) {
			rec := executeFormEvent(t, srv, ent, url.Values{"_element": {element}, "_event": {"Нажатие"}})
			resp := decodeFormEventResponse(t, rec.Body.Bytes())
			if resp.OK || resp.FocusCell != nil || !strings.Contains(resp.Error, reason) {
				t.Fatalf("неверная ячейка: ok=%v cell=%+v error=%q", resp.OK, resp.FocusCell, resp.Error)
			}
		})
	}
}
