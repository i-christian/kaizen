package disputes

import (
	"net/http"

	"qlikrasen/frontend/pages/disputes"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/form"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/securityutils"

	"github.com/google/uuid"
)

type DisputeHandler struct {
	srv *DisputeService
}

func NewDisputeHandler(srv *DisputeService) *DisputeHandler {
	return &DisputeHandler{srv: srv}
}

func (h *DisputeHandler) GetDisputeModal(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrNotPermitted.Error(), http.StatusUnauthorized)
		return
	}

	isAdmin := user.Role == string(database.IdentityUserRoleAdmin) || user.Role == string(database.IdentityUserRoleSupport)

	targetType := r.URL.Query().Get("target_type")
	targetID := r.URL.Query().Get("target_id")
	title := "Report an Issue"

	htmlutil.RenderComponent(w, r, h.srv.sm, disputes.DisputeModal(nil, targetType, targetID, title, isAdmin))
}

func (h *DisputeHandler) PostDispute(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrNotPermitted.Error(), http.StatusUnauthorized)
		return
	}

	f, err := form.New(r)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid form data", http.StatusBadRequest)
		return
	}

	f.Required("target_type", "target_id", "reason", "description")
	f.MinLength("description", 10)
	f.MaxLength("description", 500)

	if !f.Valid() {
		h.reRenderModal(w, r, f)
		return
	}

	req, err := h.mapFormToRequest(user, f)
	if err != nil {
		h.reRenderModal(w, r, f)
		htmlutil.RenderHTMXError(w, r, "Invalid request parameters", http.StatusBadRequest)
		return
	}

	err = h.srv.SubmitDispute(r, req)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, err.Error(), http.StatusInternalServerError)
	} else {
		h.srv.sm.Put(r.Context(), "flash", "Your report has been submitted and will be reviewed by support.")
		h.srv.sm.Put(r.Context(), "flash_type", "success")
	}

	w.Header().Set("HX-Refresh", "true")
	w.WriteHeader(http.StatusOK)
}

func (h *DisputeHandler) reRenderModal(w http.ResponseWriter, r *http.Request, f *form.Form) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrNotPermitted.Error(), http.StatusUnauthorized)
		return
	}

	isAdmin := user.Role == string(database.IdentityUserRoleAdmin) || user.Role == string(database.IdentityUserRoleSupport)

	targetType := f.Get("target_type")
	targetID := f.Get("target_id")
	htmlutil.RenderComponent(w, r, h.srv.sm, disputes.DisputeModal(f, targetType, targetID, "Report an Issue", isAdmin))
}

func (h *DisputeHandler) mapFormToRequest(user securityutils.User, f *form.Form) (CreateDisputeRequest, error) {
	targetID, err := uuid.Parse(f.Get("target_id"))
	if err != nil {
		return CreateDisputeRequest{}, err
	}

	isAdmin := user.Role == string(database.IdentityUserRoleAdmin) || user.Role == string(database.IdentityUserRoleSupport)

	req := CreateDisputeRequest{
		InitiatorID:   user.UserID,
		TargetType:    database.SupportDisputeTargetType(f.Get("target_type")),
		TargetID:      targetID,
		Reason:        database.SupportDisputeReason(f.Get("reason")),
		Description:   f.Get("description"),
		AdminOverride: isAdmin,
	}

	return req, nil
}
