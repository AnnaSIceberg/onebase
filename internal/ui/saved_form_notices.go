package ui

import (
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/ivantit66/onebase/internal/msgstatus"
)

const savedFormNoticesCookiePrefix = "onebase_saved_form_notices_"
const savedFormNoticesMaxAge = 60

// Carry the IDs of important successful-save messages to the redirected form.
// A background poll can display them on the outgoing page before navigation.
func setSavedFormNotices(w http.ResponseWriter, r *http.Request, next string, messages []string) {
	var important []string
	for _, message := range messages {
		if _, status := msgstatus.Split(message); msgstatus.IsError(status) {
			important = append(important, message)
		}
	}
	var ids []string
	for _, id := range messageReceiptIDs(r.Context(), important) {
		if id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return
	}
	dest, err := url.Parse(next)
	if err != nil {
		return
	}
	cookie := savedFormNoticeCookie(r, path.Base(dest.Path))
	cookie.Value = strings.Join(ids, ".")
	cookie.MaxAge = savedFormNoticesMaxAge
	http.SetCookie(w, &cookie)
}

func (s *Server) takeSavedFormNotices(w http.ResponseWriter, r *http.Request) []Message {
	cookie := savedFormNoticeCookie(r, path.Base(r.URL.Path))
	stored, err := r.Cookie(cookie.Name)
	if err != nil {
		return nil
	}
	cookie.MaxAge = -1
	http.SetCookie(w, &cookie)
	ids := strings.Split(stored.Value, ".")
	since := time.Now().Add(-savedFormNoticesMaxAge * time.Second)
	var notices []Message
	for _, message := range s.messages.List(userKeyFromRequest(r)) {
		if !message.Time.Before(since) && msgstatus.IsError(message.Status) && slices.Contains(ids, message.ID) {
			notices = append(notices, message)
		}
	}
	return notices
}

func savedFormNoticeCookie(r *http.Request, recordID string) http.Cookie {
	return http.Cookie{
		Name: savedFormNoticesCookiePrefix + recordID, Path: "/ui", HttpOnly: true,
		Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode,
	}
}
