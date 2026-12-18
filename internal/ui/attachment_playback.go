package ui

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/runtime"
)

type playbackContextKey struct{}

// Playback is a player observation, never a download or a preview.
// Only the stored owner is passed to the configured application callback.
func (s *Server) attachmentPlayback(w http.ResponseWriter, r *http.Request) {
	aid, err := uuid.Parse(chi.URLParam(r, "aid"))
	var event struct{ DurationMS, PlayedMS, MaxPositionMS int64 }
	body := http.MaxBytesReader(w, r.Body, 512)
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err != nil || r.Header.Get("Content-Type") != "application/json" || dec.Decode(&event) != nil || event.DurationMS < 0 || event.DurationMS > 86400000 || event.PlayedMS <= 0 || event.PlayedMS > event.DurationMS || event.MaxPositionMS < 0 || event.MaxPositionMS > event.DurationMS {
		http.Error(w, "invalid playback", 400)
		return
	}
	att, err := s.store.GetAttachment(r.Context(), aid)
	if err != nil || att == nil || attachmentAudioType(att.MimeType, att.Filename) == "" || !s.rowAllowsOwnerID(r, att.OwnerKind, att.OwnerName, "read", att.OwnerID) || s.attachmentDownloadAllowed(r.Context(), att, false) != nil {
		http.Error(w, "forbidden", 403)
		return
	}
	entity := s.ownerEntity(att.OwnerKind, att.OwnerName)
	if entity == nil || entity.AttachmentPlaybackHook == "" {
		w.WriteHeader(204)
		return
	}
	f, _, err := s.store.OpenAttachment(r.Context(), aid)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	closeRead("audio", f)
	module, name, ok := strings.Cut(entity.AttachmentPlaybackHook, ".")
	proc := s.reg.GetModuleNamespacedProc(module, name)
	if !ok || proc == nil || !proc.Export || (len(proc.Params) != 3 && len(proc.Params) != 4) {
		http.Error(w, "invalid hook", 500)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithValue(trustedDSLContext(r.Context()), playbackContextKey{}, true), 5*time.Second)
	defer cancel()
	vars, state := s.buildDSLVarsTx(ctx, runtime.NewMovementsCollector(att.OwnerName, att.OwnerID))
	defer rollbackDSLExecution(state)
	profile := interpreter.RestrictedProfile()
	profile.Context = ctx
	profile.MaxWallClock = 5 * time.Second
	owner := &interpreter.Ref{Type: att.OwnerName, Kind: metadata.Kind(att.OwnerKind), UUID: att.OwnerID.String()}
	duration, played := playbackSeconds(event.DurationMS, event.PlayedMS)
	args := []any{owner, float64(duration), float64(played)}
	if len(proc.Params) == 4 {
		// Older players only report coverage. It is a lower bound on the furthest played point.
		position := max(event.MaxPositionMS, event.PlayedMS)
		args = append(args, float64(roundedPlaybackSeconds(position)))
	}
	result, err := s.interp.CallSandboxed(proc, nil, args, profile, vars)
	if err = finishDSLExecution(state, err); err != nil || result != true {
		uiLog().Warn("playback hook failed", "hook", entity.AttachmentPlaybackHook, "error", err)
		http.Error(w, "playback rejected", 403)
		return
	}
	w.WriteHeader(204)
}

// VLC reports length and position rounded to the nearest second.
func roundedPlaybackSeconds(ms int64) int64 { return (ms + 500) / 1000 }

func playbackSeconds(durationMS, playedMS int64) (int64, int64) {
	duration, played := roundedPlaybackSeconds(durationMS), playedMS/1000
	if duration == 0 {
		return 0, 0
	}
	if played == 0 {
		played = 1
	}
	return duration, played
}
