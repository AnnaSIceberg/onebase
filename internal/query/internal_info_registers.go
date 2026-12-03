package query

import (
	"fmt"
	"strings"

	"github.com/ivantit66/onebase/internal/metadata"
)

func denyInternalInfoRegisterSources(tokens []tok, opts CompileOpts) error {
	if opts.AllowInternalInfoRegisters {
		return nil
	}
	var tables map[string]string
	for _, reg := range opts.InfoRegs {
		if !reg.Internal {
			continue
		}
		if tables == nil {
			tables = make(map[string]string)
		}
		logical := metadata.InfoRegTableLogical(reg.Name)
		tables[logical] = reg.Name
		tables[metadata.InfoRegTableName(reg.Name)] = reg.Name
		for _, legacy := range metadata.LegacySQLIdents(logical) {
			tables[legacy] = reg.Name
		}
	}
	if len(tables) == 0 {
		return nil
	}
	for i, token := range tokens {
		if token.kind != tIdent && token.kind != tStr {
			continue
		}
		// SQLite accepts quoted strings as table names. Keep physical names
		// reserved in either token form, including inside nested queries.
		name := tables[strings.ToLower(token.val)]
		if token.kind == tIdent && isInfoRegType(upperFast(token.val)) &&
			i+2 < len(tokens) && tokens[i+1].kind == tDot && tokens[i+2].kind == tIdent {
			name = tables[sourceToTable(upperFast(token.val), tokens[i+2].val)]
		}
		if name != "" {
			return fmt.Errorf("служебный регистр %q недоступен в этом запросе", name)
		}
	}
	return nil
}
