package reviews

import (
	"net/http"

	"qlikrasen/frontend/pages/reviews"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/form"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/securityutils"

	"github.com/google/uuid"
)

type ReviewHandler struct {
	srv *ReviewService
}

func NewReviewHandler(srv *ReviewService) *ReviewHandler {
	return &ReviewHandler{srv: srv}
}

func (h *ReviewHandler) GetReviewModal(w http.ResponseWriter, r *http.Request) {
	target := database.ReviewsTargetType(r.URL.Query().Get("target"))
	targetID := r.URL.Query().Get("target_id")
	contextType := database.ReviewsContextType(r.URL.Query().Get("context_type"))
	contextID := r.URL.Query().Get("context_id")
	title := "Leave a Review"

	htmlutil.RenderComponent(w, r, h.srv.sm, reviews.ReviewModal(nil, target, targetID, contextType, contextID, title))
}

func (h *ReviewHandler) PostReview(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	f, err := form.New(r)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid form payload structural data", http.StatusBadRequest)
		return
	}

	f.Required("rating", "target_type", "target_id")
	f.MinLength("comment", 10)
	f.MaxLength("comment", 250)

	if !f.Valid() {
		h.reRenderModal(w, r, f)
		return
	}

	req := h.mapFormToRequest(user.UserID, f)
	err = h.srv.SubmitReview(r.Context(), req)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, err.Error(), http.StatusInternalServerError)
		return
	} else {
		h.srv.sm.Put(r.Context(), "flash", "Thank you for your feedback!")
		h.srv.sm.Put(r.Context(), "flash_type", "success")
	}

	w.Header().Set("HX-Refresh", "true")
	w.WriteHeader(http.StatusOK)
}

func (h *ReviewHandler) reRenderModal(w http.ResponseWriter, r *http.Request, f *form.Form) {
	target := database.ReviewsTargetType(f.Get("target_type"))
	targetID := f.Get("target_id")
	contextType := database.ReviewsContextType(f.Get("context_type"))
	contextID := f.Get("context_id")
	htmlutil.RenderComponent(w, r, h.srv.sm, reviews.ReviewModal(f, target, targetID, contextType, contextID, "Leave a Review"))
}

func (h *ReviewHandler) mapFormToRequest(uid uuid.UUID, f *form.Form) CreateReviewRequest {
	rating := f.GetInt("rating")
	targetID, _ := uuid.Parse(f.Get("target_id"))
	contextID, _ := uuid.Parse(f.Get("context_id"))

	req := CreateReviewRequest{
		ReviewerID: uid,
		Rating:     int32(rating),
		Comment:    f.Get("comment"),
		TargetType: database.ReviewsTargetType(f.Get("target_type")),
		TargetID:   targetID,
	}

	if contextID != uuid.Nil {
		req.ContextID = uuid.NullUUID{UUID: contextID, Valid: true}
		req.ContextType = database.ReviewsContextType(f.Get("context_type"))
	}

	return req
}
