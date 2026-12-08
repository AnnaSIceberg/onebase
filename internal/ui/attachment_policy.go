package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/ivantit66/onebase/internal/dsl/interpreter"
	"github.com/ivantit66/onebase/internal/metadata"
	"github.com/ivantit66/onebase/internal/runtime"
	"github.com/ivantit66/onebase/internal/storage"
)

// CheckAttachmentPolicy applies an application rule after the caller has
// checked the ordinary owner permission. The hook receives the owner reference,
// attachment ID, trusted purpose and operation, and returns a denial message
// or an empty string. Policy execution can read the stored state only.
func (s *Server) CheckAttachmentPolicy(ctx context.Context, att *storage.Attachment, operation string) error {
	denied := errors.New("Нет доступа к вложению")
	if att == nil {
		return denied
	}
	var hook string
	if entity := s.ownerEntity(att.OwnerKind, att.OwnerName); entity != nil {
		hook = entity.AttachmentAccessHook
	}
	if hook == "" {
		if att.Purpose == "" {
			return nil
		}
		return denied
	}
	module, name, ok := strings.Cut(hook, ".")
	if !ok || s.interp == nil {
		return denied
	}
	proc := s.reg.GetModuleNamespacedProc(module, name)
	if proc == nil || !proc.Export || len(proc.Params) != 4 {
		return denied
	}
	ctx, cancel := context.WithTimeout(storage.ReadOnlyContext(trustedDSLContext(ctx)), 3*time.Second)
	defer cancel()
	vars, state := s.buildDSLVarsTx(ctx, runtime.NewMovementsCollector(att.OwnerName, att.OwnerID))
	defer rollbackDSLExecution(state)
	profile := interpreter.RestrictedProfile()
	profile.Context = ctx
	profile.MaxWallClock = 3 * time.Second
	owner := &interpreter.Ref{Type: att.OwnerName, Kind: metadata.Kind(att.OwnerKind), UUID: att.OwnerID.String()}
	result, err := s.interp.CallSandboxed(proc, nil, []any{owner, att.ID.String(), att.Purpose, operation}, profile, vars)
	if err = finishDSLExecution(state, err); err != nil {
		uiLog().Warn("attachment access hook failed", "entity", att.OwnerName, "hook", hook, "error", err)
		return denied
	}
	message, ok := result.(string)
	if !ok {
		return denied
	}
	if message != "" {
		return errors.New(message)
	}
	return nil
}

func (s *Server) attachmentDownloadAllowed(ctx context.Context, att *storage.Attachment, uploaderPreview bool) error {
	operation := "read"
	if uploaderPreview {
		operation = "preview"
	}
	return s.CheckAttachmentPolicy(ctx, att, operation)
}
