package handlers

import (
	"log/slog"
	"net/http"

	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/mail"
)

// NotifyTaskAssigned emails a team member that a bid-workspace task was
// assigned to them. The frontend calls this right after adding the task.
func (h *ProjectsHandler) NotifyTaskAssigned(w http.ResponseWriter, r *http.Request) {
	if h.mailer == nil || !h.mailer.Enabled() {
		httpx.WriteSuccess(w, http.StatusOK, map[string]any{"sent": false})
		return
	}
	var req struct {
		Email       string `json:"email"`
		FirstName   string `json:"first_name"`
		TaskTitle   string `json:"task_title"`
		ProjectName string `json:"project_name"`
		AssignedBy        string `json:"assigned_by"`
		DueDate           string `json:"due_date"`
		DocumentRequired  bool   `json:"document_required"`
	}
	if !decodeBody(w, r, &req) || req.Email == "" || req.TaskTitle == "" {
		return
	}
	subject, text, html := mail.TaskAssignedEmail(req.FirstName, req.TaskTitle, req.ProjectName, req.AssignedBy, req.DueDate, req.DocumentRequired)
	slog.Info("sending task assignment email", "to", req.Email, "task", req.TaskTitle)
	go func() {
		if err := h.mailer.SendHTML(req.Email, subject, text, html); err != nil {
			slog.Error("task assignment email failed", "error", err, "to", req.Email)
			return
		}
		slog.Info("task assignment email sent", "to", req.Email)
	}()
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"sent": true})
}
