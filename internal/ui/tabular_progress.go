package ui

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/shopspring/decimal"
)

const tabularProgressType = "application/x-ndjson"

// Clients without streaming support receive the ordinary JSON form response.
func tabularProgressBuiltin(w http.ResponseWriter, r *http.Request, enc *json.Encoder) interpreter.BuiltinFunc {
	last := 0
	started := false
	var lastText string
	return func(args []any, _ string, _ int) (any, error) {
		if len(args) < 2 || len(args) > 3 {
			return nil, fmt.Errorf("СообщитьПрогрессФормирования: нужны число завершённых этапов и общее число этапов")
		}
		done, doneOK := args[0].(decimal.Decimal)
		total, totalOK := args[1].(decimal.Decimal)
		if !doneOK || !totalOK || !done.IsInteger() || !total.IsInteger() || done.IsNegative() || !total.IsPositive() ||
			done.GreaterThan(total) || total.GreaterThan(decimal.NewFromInt(1000000)) {
			return nil, fmt.Errorf("СообщитьПрогрессФормирования: неверное число этапов")
		}
		percent := int(100 * done.IntPart() / total.IntPart())
		var text string
		if len(args) == 3 {
			text, _ = args[2].(string)
			if runes := []rune(text); len(runes) > 250 {
				text = string(runes[:250])
			}
		}
		repeated := started && percent == last && (text == "" || text == lastText)
		if r.Header.Get("Accept") != tabularProgressType || percent < last || repeated || (!started && percent == 0 && text == "") || percent >= 100 {
			return nil, nil
		}
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		if !started {
			// Publication may set a cookie, so allocate it before sending headers.
			if err := ensureTabularSession(w, r); err != nil {
				return nil, err
			}
			w.Header().Set("Content-Type", tabularProgressType)
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header().Set("X-Accel-Buffering", "no")
		}
		last, lastText, started = percent, text, true
		if err := enc.Encode(struct {
			Progress int    `json:"progress"`
			Text     string `json:"text,omitempty"`
		}{percent, text}); err != nil {
			return nil, err
		}
		err := http.NewResponseController(w).Flush()
		if err == http.ErrNotSupported {
			return nil, nil
		}
		return nil, err
	}
}
