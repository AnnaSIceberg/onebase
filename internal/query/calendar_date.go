package query

import (
	"fmt"
	"time"
)

func validateCalendarDateCalls(tokens []tok) error {
	for i, token := range tokens {
		if token.kind != tIdent || lowerFast(token.val) != "календарнаядата" || i+1 == len(tokens) || tokens[i+1].kind != tLParen {
			continue
		}
		end := scalarCallEnd(tokens, i)
		if end < 0 {
			return fmt.Errorf("КалендарнаяДата: ожидаются момент и строка с именем часового пояса IANA")
		}
		args := splitTopLevelArgs(tokens[i+2 : end])
		if len(args) != 2 || len(args[0]) == 0 || len(args[1]) != 1 || args[1][0].kind != tStr {
			return fmt.Errorf("КалендарнаяДата: ожидаются момент и строка с именем часового пояса IANA")
		}
		zone := args[1][0].val
		if zone == "" || zone == "Local" {
			return fmt.Errorf("КалендарнаяДата: укажите явный часовой пояс IANA")
		}
		if _, err := time.LoadLocation(zone); err != nil {
			return fmt.Errorf("КалендарнаяДата: неизвестный часовой пояс %q", zone)
		}
	}
	return nil
}

// calendarDateSQL projects an instant onto an ISO civil date in the requested
// zone. PostgreSQL's date cast follows timezone(), so it cannot use the session zone.
func calendarDateSQL(dialect string, moment []tok, zone tok) []tok {
	if dialect == "sqlite" {
		sql := append(tokenizeFragment("ob_calendar_date("), moment...)
		return append(sql, tok{kind: tComma, val: ","}, zone, tok{kind: tRParen, val: ")"})
	}
	sql := append(tokenizeFragment("CAST(timezone("), zone)
	sql = append(sql, tokenizeFragment(", CAST(")...)
	sql = append(sql, moment...)
	return append(sql, tokenizeFragment(" AS TIMESTAMPTZ)) AS DATE)")...)
}
