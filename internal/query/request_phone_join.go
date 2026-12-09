package query

import (
	"strings"

	"github.com/ivantit66/onebase/internal/i18n/i18nerr"
	"github.com/ivantit66/onebase/internal/metadata"
)

const requestPhoneJoinName = "телефонызаявоксовпадают"
const requestCallPhoneJoinName = "звонокпотелефонузаявки"

var requestPhoneFields = []string{"телефонмобильный", "телефондомашний", "телефонрабочий"}

func (tr *translator) emitRequestPhoneJoin() error {
	if !tr.opts.CompareRequestPhones {
		return i18nerr.New("Сопоставление телефонов заявок доступно только в настроенном встроенном отчёте")
	}

	call := tr.pos - 1
	scope, ok := tr.sourceCtx.scopeIDAt(call)
	left, right := tr.peek(1), tr.peek(3)
	if !ok || tr.sourceCtx.scopes[scope].parent >= 0 || tr.sourceCtx.sectionAt(call) != sectionFrom ||
		left.kind != tIdent || right.kind != tIdent || tr.peek(2).kind != tComma || tr.peek(4).kind != tRParen {
		return requestPhoneJoinArgsError()
	}
	leftAlias, rightAlias := lowerFast(left.val), lowerFast(right.val)
	joined := tr.onSourceAliases[scope]
	if leftAlias == rightAlias || joined == "" || joined != leftAlias && joined != rightAlias {
		return requestPhoneJoinArgsError()
	}
	leftColumns, leftOK := tr.phoneJoinColumns(scope, call, leftAlias, leftAlias == joined, "А_Заявка", requestPhoneFields)
	rightColumns, rightOK := tr.phoneJoinColumns(scope, call, rightAlias, rightAlias == joined, "А_Заявка", requestPhoneFields)
	if !leftOK || !rightOK {
		return requestPhoneJoinArgsError()
	}

	// Keep the report's exact string equality and its three ignored values.
	// These are server-only predicates, never expressions in the result.
	rightSet := strings.Join(rightColumns, ", ")
	comparisons := make([]string, 0, len(leftColumns))
	for _, col := range leftColumns {
		comparisons = append(comparisons, "("+col+" NOT IN ('', '(   )   -  -', '(495)   -  -') AND "+col+" IN ("+rightSet+"))")
	}
	tr.emit("(" + strings.Join(comparisons, " OR ") + ")")
	tr.pos += 5
	return nil
}

func requestPhoneJoinArgsError() error {
	return i18nerr.New("Сопоставление телефонов заявок ожидает два псевдонима А_Заявка в условии ПО")
}

func (tr *translator) phoneJoinColumns(scope, call int, alias string, joined bool, entityName string, fields []string) ([]string, bool) {
	typ, source, known := tr.columnSourceAt(call, fields[0], alias)
	if !known || typ != metadata.FieldTypeString || source.tokenPos < 0 || source.tokenPos+4 >= call {
		return nil, false
	}
	sourceScope, sameScope := tr.sourceCtx.scopeIDAt(source.tokenPos)
	kind := upperFast(tr.tokens[source.tokenPos].val)
	entity := tr.tokens[source.tokenPos+2].val
	aliasKeyword, hasAlias := sqlKW(tr.tokens[source.tokenPos+3].val)
	if !sameScope || sourceScope != scope || !hasAlias || aliasKeyword != "AS" ||
		tr.tokens[source.tokenPos+4].kind != tIdent || lowerFast(tr.tokens[source.tokenPos+4].val) != alias ||
		(kind != "ДОКУМЕНТ" && kind != "DOCUMENT") || !strings.EqualFold(entity, entityName) {
		return nil, false
	}
	if joined {
		on := source.tokenPos + 5
		keyword, ok := sqlKW(tr.tokens[on].val)
		if on >= call || !ok || keyword != "ON" {
			return nil, false
		}
	}
	physical := sourcePhysicalColumns(kind, entity, tr.opts)
	columns := make([]string, 0, len(fields))
	for _, field := range fields {
		if physical[field] == "" ||
			(field != "дата" && field != "созданмико" && source.fields[field] != metadata.FieldTypeString) {
			return nil, false
		}
		columns = append(columns, source.qualifier+"."+physical[field])
	}
	return columns, true
}

// emitRequestCallPhoneJoin compares protected values in the JOIN only.
// A report never gets the phone columns as part of its result.
func (tr *translator) emitRequestCallPhoneJoin() error {
	if !tr.opts.CompareRequestPhones {
		return i18nerr.New("Сопоставление звонков по телефону доступно только во встроенном отчёте")
	}
	at := tr.pos - 1
	scope, ok := tr.sourceCtx.scopeIDAt(at)
	bidToken, firstToken, callToken := tr.peek(1), tr.peek(3), tr.peek(5)
	if !ok || tr.sourceCtx.scopes[scope].parent >= 0 || tr.sourceCtx.sectionAt(at) != sectionFrom ||
		bidToken.kind != tIdent || firstToken.kind != tIdent || callToken.kind != tIdent ||
		tr.peek(2).kind != tComma || tr.peek(4).kind != tComma || tr.peek(6).kind != tRParen {
		return requestCallPhoneJoinArgsError()
	}
	bid, first, call := lowerFast(bidToken.val), lowerFast(firstToken.val), lowerFast(callToken.val)
	if bid == first || bid == call || first == call || tr.onSourceAliases[scope] != call {
		return requestCallPhoneJoinArgsError()
	}
	callFields := []string{"науфон_номерзвонящего", "дата", "созданмико"}
	bidFields := append(append([]string(nil), requestPhoneFields...), "дата")
	bidCols, bidOK := tr.phoneJoinColumns(scope, at, bid, false, "А_Заявка", bidFields)
	firstCols, firstOK := tr.phoneJoinColumns(scope, at, first, false, "А_Звонок", callFields[:1])
	callCols, callOK := tr.phoneJoinColumns(scope, at, call, true, "А_Звонок", callFields)
	if !bidOK || !firstOK || !callOK {
		return requestCallPhoneJoinArgsError()
	}

	caller, date, isMIKO := callCols[0], callCols[1], callCols[2]
	start := "datetime(" + bidCols[3] + ", '-6 months', 'floor')"
	callDate := "datetime(" + date + ")"
	if dialectOrDefault(tr.opts.Dialect).Name() == "postgres" {
		start = "CAST(" + bidCols[3] + " AS timestamp) - interval '6 months'"
		callDate = "CAST(" + date + " AS timestamp)"
	}
	matches := []string{"(length(trim(" + firstCols[0] + ")) >= 5 AND " + phoneEqualsCaller(firstCols[0], caller) + ")"}
	for _, phone := range bidCols[:3] {
		normalized := phone
		for _, separator := range []string{" ", "(", ")", "-"} {
			normalized = "replace(" + normalized + ", '" + separator + "', '')"
		}
		matches = append(matches, "("+normalized+" <> '' AND "+phoneEqualsCaller(normalized, caller)+")")
	}
	tr.emit("(" + isMIKO + " AND " + callDate + " >= " + start + " AND length(" + caller + ") >= 10 AND " +
		caller + " NOT IN ('anonymous', '4957237230', '4950000001') AND (" + strings.Join(matches, " OR ") + "))")
	tr.pos += 7
	return nil
}

func phoneEqualsCaller(phone, caller string) string {
	return "(" + caller + " = " + phone + " OR " + caller + " = ('7' || " + phone + "))"
}

func requestCallPhoneJoinArgsError() error {
	return i18nerr.New("Сопоставление звонков ожидает псевдонимы заявки, её первичного звонка и присоединяемого звонка в условии ПО")
}
