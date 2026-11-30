package auth

import (
	"errors"
	"net/http"
)

func (h *Handlers) checkLoginGate(w http.ResponseWriter, r *http.Request, user *User, jsonReply bool) error {
	if h.LoginGate == nil {
		return nil
	}
	message, err := h.LoginGate(r.Context(), user)
	status := http.StatusForbidden
	if err != nil {
		logInternalError(r, "проверка ограничения при входе", err)
		message = "Служба аутентификации временно недоступна"
		status = http.StatusServiceUnavailable
	}
	if message == "" {
		return nil
	}
	if jsonReply {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		respondJSONTo(w, map[string]any{"error": message})
	} else {
		h.renderLoginError(w, r, status, message)
	}
	return errors.New(message)
}
