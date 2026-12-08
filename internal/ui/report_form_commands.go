package ui

import (
	"context"
	"net/url"
	"strings"

	"github.com/ivantit66/onebase/internal/auth"
	reportpkg "github.com/ivantit66/onebase/internal/report"
)

func (s *Server) reportWriteAction(ctx context.Context, rep *reportpkg.Report) *reportpkg.FormActionWrite {
	if rep == nil || rep.External || rep.FormActions == nil || rep.ResultProc == "" || strings.TrimSpace(rep.Query) == "" {
		return nil
	}
	action := rep.FormActions.Write
	if action == nil || action.Label == "" || action.Procedure == "" || strings.EqualFold(action.Procedure, rep.ResultProc) ||
		!s.canCtx(ctx, "inforeg", action.Register, "write") || !s.canCtx(ctx, "inforeg", action.Register, "read") ||
		s.reg.GetInfoRegister(action.Register) == nil {
		return nil
	}
	for _, param := range rep.Params {
		if param.Name == action.EnabledBy && param.Type == "bool" && param.Context == nil {
			return action
		}
	}
	return nil
}

type reportActionLink struct {
	Label string
	URL   string
}

func (s *Server) prepareReportActions(ctx context.Context, data map[string]any) {
	rep, _ := data["Report"].(*reportpkg.Report)
	if rep == nil || rep.External || rep.FormActions == nil {
		return
	}
	links := make([]reportActionLink, 0, len(rep.FormActions.Links))
	user := auth.UserFromContext(ctx)
	if user != nil && user.ID != "" && len(rep.FormActions.RememberParams) > 0 {
		data["ReportParamMemory"] = map[string]any{
			"key":    "onebase.report.params/" + rep.Name + "/" + user.ID,
			"fields": rep.FormActions.RememberParams,
		}
	}
	for _, link := range rep.FormActions.Links {
		kind, name, found := strings.Cut(link.Target, ":")
		if !found || name == "" || link.Label == "" {
			continue
		}
		var permission string
		switch kind {
		case "processor":
			permission = "run"
		case "inforeg":
			permission = "read"
		default:
			continue
		}
		allowed := s.canCtx(ctx, kind, name, permission)
		if link.AdminOnly && (!allowed || user == nil || !user.IsAdmin) {
			links = append(links, reportActionLink{Label: link.Label})
		} else if allowed {
			links = append(links, reportActionLink{Label: link.Label, URL: "/ui/" + kind + "/" + url.PathEscape(strings.ToLower(name))})
		}
	}
	data["ReportActionLinks"] = links
	data["ReportExclusiveFlags"] = rep.FormActions.ExclusiveFlags
	if settings := rep.FormActions.Settings; settings != nil && s.canCtx(ctx, "processor", settings.Processor, "run") {
		if proc := s.reg.GetProcessor(settings.Processor); proc != nil && pickProcessorManagedFormCtx(ctx, proc) != nil {
			data["ReportSettingsProcessorURL"] = "/ui/processor/" + url.PathEscape(strings.ToLower(proc.Name))
			data["ReportSettingsTab"] = settings
		}
	}
	data["ReportWriteAction"] = s.reportWriteAction(ctx, rep)
}
