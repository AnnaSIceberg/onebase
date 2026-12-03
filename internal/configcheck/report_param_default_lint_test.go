package configcheck

import (
	"path/filepath"
	"strings"
	"testing"
)

// Линт обязан знать ровно те ключи параметра отчёта, которые читает модель.
// `default` модель теперь читает — предупреждать о нём нельзя: линт говорил бы
// «загрузчик его игнорирует» про работающую возможность. А `required` она
// по-прежнему не знает, и предупреждение о нём остаётся: разрешённый ключ молча
// ничего бы не делал.
func TestLintYAML_ReportParamDefaultKnown_RequiredStillWarns(t *testing.T) {
	dir := t.TempDir()
	mkFile(t, filepath.Join(dir, "reports", "просроченные.yaml"), `name: ПросроченныеЗадачи
query: ВЫБРАТЬ Наименование ИЗ Справочник.Задача ГДЕ Срок < &НаДату
params:
  - name: НаДату
    type: date
    default: "{{today}}"
  - name: Исполнитель
    type: string
    required: true
  - name: Филиал
    type: reference:Филиалы
    save_in_preset: true
    default_if_user_card:
      user_card:
        catalog: Пользователи
        account_field: УчётнаяЗапись
        table_part: СписокНаправлений
        column: Направление.Филиал
        complete_set: true
      copy_reference: true
`)

	var requiredWarning bool
	for _, issue := range CheckLintYAML(dir) {
		if issue.Code != "metadata.unvalidated-key" {
			continue
		}
		if !strings.Contains(issue.Message, "required") {
			t.Fatalf("линтер не знает поддерживаемый ключ параметра отчёта: %+v", issue)
		}
		requiredWarning = true
	}
	if !requiredWarning {
		t.Fatal("required у параметра отчёта принят молча, хотя report.Param такого поля не знает")
	}
}
