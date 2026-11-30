package support

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"qlikrasen/frontend/pages/support"
	"qlikrasen/frontend/pages/support/tutor_review"
	"qlikrasen/frontend/pkg/cards"
	"qlikrasen/frontend/pkg/hubshell"
	"qlikrasen/frontend/pkg/toast"
	"qlikrasen/internal/database"
	"qlikrasen/internal/messaging/meetings"
	"qlikrasen/internal/pkg/audit"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/form"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"

	"github.com/Rhymond/go-money"
	"github.com/google/uuid"
)

// SupportHandler encapsulates the dependencies for HTTP routing
type SupportHandler struct {
	service        *SupportService
	meetingService *meetings.MeetingService
}

// NewSupportHandler creates a new instance of the SupportHandler
func NewSupportHandler(m *meetings.MeetingService, s *SupportService) *SupportHandler {
	return &SupportHandler{
		service:        s,
		meetingService: m,
	}
}

func (h *SupportHandler) Dashboard(w http.ResponseWriter, r *http.Request) {
	stats, err := h.service.GetDashboardStats(r.Context())
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to get support dashboard stats",
			Details: map[string]string{"error": err.Error()},
		})

		stats = support.SupportDashStats{}
	}

	htmlutil.RenderComponent(
		w,
		r,
		h.service.sessionManager,
		support.SupportDashboard(stats),
	)
}

func (h *SupportHandler) SupportOps(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/support/tickets", http.StatusSeeOther)
}

func (h *SupportHandler) getStaffProfile(ctx context.Context, userID uuid.UUID) (database.GetStaffProfileRow, bool) {
	profile, err := h.service.GetStaffProfile(ctx, userID)
	if err != nil {
		return database.GetStaffProfileRow{}, false
	}
	return profile, true
}

// ManageVerifications handles the paginated verifications tab in the Ops Hub
func (h *SupportHandler) ManageVerifications(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrAuthRequired.Error(), http.StatusUnauthorized)
		return
	}

	profile, found := h.getStaffProfile(r.Context(), user.UserID)
	if !found || !profile.CanVerifyTutors {
		htmlutil.RenderHTMXError(w, r, "Unauthorized: You do not have permission to verify tutors.", http.StatusForbidden)
		return
	}

	sub := r.URL.Query().Get("sub")
	if sub == "" {
		sub = "pending"
	}
	page := r.URL.Query().Get("page")

	config := hubshell.HubConfig{
		BaseURL:       "/support",
		Key:           "verifications",
		ActionTrigger: "#content-area",
		ActionPushURL: true,
	}

	if sub == "verified" {
		search := strings.TrimSpace(r.URL.Query().Get("search"))
		result, err := h.service.GetVerifiedTutors(r.Context(), page, search)
		if err != nil {
			htmlutil.RenderHTMXError(w, r, "Failed to load verified tutors", http.StatusInternalServerError)
			errutil.LogError(h.service.logger, errutil.LogDetails{
				Message: "failed to list verified tutors",
				Details: map[string]string{"error": err.Error()},
			})
			return
		}

		config.Title = "Verified Tutors"
		config.Description = "Active tutors approved to teach on the platform."
		config.ActionLabel = "Reviews"
		config.ActionURL = "/support/verifications?sub=pending"
		config.SecondaryActions = support.VerifiedTutorsSearch(result.Search)
		config.Content = support.VerifiedTutorsTable(
			result.Tutors,
			result.Pagination.Page,
			result.Pagination.TotalPages,
			result.Total,
			result.Search,
		)
		config.Guide = cards.PageGuide(
			"Verified Tutors Directory",
			"Active tutors approved to teach on the platform.",
			[]string{
				"Inspect active profiles, verified subjects, and credentials.",
				"Use Manage to revoke individual subjects or freeze accounts if needed.",
				"Tutors submitting new credentials also appear in Pending Reviews.",
			},
			"guide-verifications",
		)
	} else {
		result, err := h.service.GetPendingTutors(r.Context(), page)
		if err != nil {
			htmlutil.RenderHTMXError(w, r, "Failed to load pending tutor applications", http.StatusInternalServerError)
			errutil.LogError(h.service.logger, errutil.LogDetails{
				Message: "failed to list pending tutors",
				Details: map[string]string{"error": err.Error()},
			})
			return
		}

		config.Title = "Verifications"
		config.Description = "Manage tutor onboarding and quality control."
		config.ActionLabel = "Verified"
		config.ActionURL = "/support/verifications?sub=verified"
		config.Content = support.TutorVerificationsTable(
			result.Tutors,
			result.Pagination.Page,
			result.Pagination.TotalPages,
			result.Total,
		)
		config.Guide = cards.PageGuide(
			"Tutor Verifications",
			"Every tutor must pass identity and credential checks before their profile goes live.",
			[]string{
				"Documents must be clear and government-issued.",
				"Subject competency requires valid academic proof.",
				"Finalize the profile only when all items are checked.",
			},
			"guide-verifications",
		)
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, hubshell.HubShell(r, config, support.SupportHubTabs(profile)))
}

// ReviewTutor renders the detailed application view for a specific tutor
func (h *SupportHandler) ReviewTutor(w http.ResponseWriter, r *http.Request) {
	tutorID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid Tutor ID")
		return
	}

	applicationData, err := h.service.GetTutorApplication(r.Context(), tutorID)
	if err != nil || len(applicationData) == 0 {
		errutil.BadServerErrResponse(w, "Failed to load tutor application data")
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to load tutor application data",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		return
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, tutor_review.TutorApplicationDetail(applicationData))
}

// ApproveSubject handles the post request to verify a tutor's subject competency
func (h *SupportHandler) ApproveSubject(w http.ResponseWriter, r *http.Request) {
	variantID, err := uuid.Parse(r.PathValue("variant_id"))
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid Variant selected", http.StatusBadRequest)
		return
	}

	tutorID, err := h.service.VerifyTutorVariant(r.Context(), r, variantID)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to approve subject",
			Details: map[string]string{"error": err.Error()},
		})
		htmlutil.RenderHTMXError(w, r, "Failed to approve subject, something went wrong.", http.StatusInternalServerError)
		return
	}

	applicationData, err := h.service.GetTutorApplication(r.Context(), tutorID)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Subject approved but failed to refresh state.", http.StatusInternalServerError)
		return
	}

	badge := tutor_review.SubjectStatusBadge(variantID, database.SubjectsVerificationStatusVerified, "true")

	htmlutil.RenderSuccessAndClearTarget(
		w, r, "Subject approved successfully",
		tutor_review.TutorStateUpdate(badge, applicationData),
	)
}

// GetRejectSubjectModal renders the confirmation modal for rejecting a subject
func (h *SupportHandler) GetRejectSubjectModal(w http.ResponseWriter, r *http.Request) {
	variantID := r.PathValue("id")
	if _, err := uuid.Parse(variantID); err != nil {
		errutil.BadRequestResponse(w, "Invalid Variant ID")
		return
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, tutor_review.RejectSubjectModal(variantID))
}

// RejectSubject handles the post request to reject a tutor's subject competency
func (h *SupportHandler) RejectSubject(w http.ResponseWriter, r *http.Request) {
	variantID, err := uuid.Parse(r.PathValue("variant_id"))
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid Variant selected", http.StatusBadRequest)
		return
	}

	err = h.service.RejectTutorVariant(r.Context(), r, variantID)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to reject subject",
			Details: map[string]string{
				"error": err.Error(),
			},
		})

		htmlutil.RenderHTMXError(w, r, "Failed to reject subject, something went wrong.", http.StatusInternalServerError)

		return
	}

	htmlutil.RenderSuccessAndClearTarget(
		w, r, "Subject rejected",
		tutor_review.SubjectStatusBadge(variantID, database.SubjectsVerificationStatusRejected, "true"),
	)
}

// ApproveDocument handles the post request to verify a qualification document
func (h *SupportHandler) ApproveDocument(w http.ResponseWriter, r *http.Request) {
	qualID, err := uuid.Parse(r.PathValue("qualification_id"))
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid qualification selected", http.StatusBadRequest)
		return
	}

	tutorID, err := h.service.VerifyTutorQualification(r.Context(), r, qualID)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to verify tutor qualification document",
			Details: map[string]string{"error": err.Error()},
		})
		htmlutil.RenderHTMXError(w, r, "Failed to verify document, something went wrong.", http.StatusInternalServerError)
		return
	}

	applicationData, err := h.service.GetTutorApplication(r.Context(), tutorID)
	if err != nil {
		h.service.sessionManager.Put(r.Context(), "flash", "Qualification accepted.")
		h.service.sessionManager.Put(r.Context(), "flash_type", "success")
		htmlutil.HtmxRedirect(w, r, r.Referer())
		return
	}

	badge := tutor_review.DocumentStatusBadge(qualID, database.SubjectsVerificationStatusVerified, "true")

	htmlutil.RenderSuccessAndClearTarget(
		w, r, "Qualification accepted.",
		tutor_review.TutorStateUpdate(badge, applicationData),
	)
}

// GetRejectDocumentModal renders the feedback modal for flagging a qualification
func (h *SupportHandler) GetRejectDocumentModal(w http.ResponseWriter, r *http.Request) {
	qualID := r.PathValue("id")
	if _, err := uuid.Parse(qualID); err != nil {
		errutil.BadRequestResponse(w, "Invalid Qualification ID")
		return
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, tutor_review.RejectQualificationModal(qualID))
}

// RejectDocument handles the post request to reject a qualification document
func (h *SupportHandler) RejectDocument(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid input data", http.StatusBadRequest)

		return
	}

	qualID, err := uuid.Parse(r.PathValue("qualification_id"))
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid qualification selected", http.StatusBadRequest)
		return
	}

	reason := r.FormValue("rejection_reason")
	if reason == "" {
		reason = "Document does not meet verification standards."
	}

	err = h.service.RejectTutorQualification(r.Context(), r, qualID, reason)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to reject tutor qualification document",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		htmlutil.RenderHTMXError(w, r, "Failed to reject document, something went wrong.", http.StatusInternalServerError)
		return
	}

	htmlutil.RenderSuccessAndClearTarget(
		w, r, "Qualification rejected",
		tutor_review.DocumentStatusBadge(qualID, database.SubjectsVerificationStatusRejected, "true"),
	)
}

// RejectTutorModal renders the confirmation and feedback modal for rejecting a tutor application
func (h *SupportHandler) RejectTutorModal(w http.ResponseWriter, r *http.Request) {
	tutorID := r.PathValue("id")
	if _, err := uuid.Parse(tutorID); err != nil {
		errutil.BadRequestResponse(w, "Invalid Tutor ID")
		return
	}

	htmlutil.RenderComponent(w, r, nil, tutor_review.RejectProfileModal(tutorID))
}

// RejectTutor processes the total rejection of a tutor profile and fires the worker email
func (h *SupportHandler) RejectTutor(w http.ResponseWriter, r *http.Request) {
	tutorID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Wrong tutor selection.", http.StatusBadRequest)
		return
	}

	if err := r.ParseForm(); err != nil {
		errutil.BadRequestResponse(w, "Form parsing error")
		return
	}
	reason := r.FormValue("reason")

	err = h.service.RejectTutorProfile(r.Context(), r, tutorID, reason)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to execute final rejection of tutor profile",
			Details: map[string]string{"error": err.Error()},
		})

		htmlutil.RenderHTMXError(w, r, "Failed to reject tutor application.", http.StatusInternalServerError)
		return
	}

	h.service.sessionManager.Put(r.Context(), "flash", "Tutor profile application rejected.")
	h.service.sessionManager.Put(r.Context(), "flash_type", "info")

	htmlutil.HtmxRedirect(w, r, "/support/verifications")
}

// FinalizeTutor processes the final approval of a tutor's profile
func (h *SupportHandler) FinalizeTutor(w http.ResponseWriter, r *http.Request) {
	tutorID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid Tutor ID")
		return
	}

	err = h.service.FinalizeTutorProfile(r.Context(), r, tutorID)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to approve tutor review",
			Details: map[string]string{
				"error": err.Error(),
			},
		})

		htmlutil.RenderComponent(w, r, nil, htmlutil.WrapOOB("#toast-container", toast.Toast("Failed to approve tutor, something went wrong.", "error")))
		return
	}

	h.service.sessionManager.Put(r.Context(), "flash", "Tutor profile fully verified!")
	h.service.sessionManager.Put(r.Context(), "flash_type", "success")

	htmlutil.HtmxRedirect(w, r, "/support/verifications")
}

// ManageRooms handles the live rooms tab in the Ops Hub
func (h *SupportHandler) ManageRooms(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrAuthRequired.Error(), http.StatusUnauthorized)
		return
	}

	profile, found := h.getStaffProfile(r.Context(), user.UserID)
	if !found {
		htmlutil.RenderHTMXError(w, r, "Unauthorized: You do not have permission to access rooms.", http.StatusForbidden)

		return
	}

	livekitRooms, err := h.meetingService.GetActiveRooms(r.Context())
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to fetch livekit rooms for support",
			Details: map[string]string{"error": err.Error()},
		})
	}

	var activeRooms []support.ActiveRoomDTO
	for _, room := range livekitRooms {
		roomType, refID, _ := meetings.ParseRoomID(room.Name)

		creationTime := time.Unix(room.CreationTime, 0)
		uptime := time.Since(creationTime)

		activeRooms = append(activeRooms, support.ActiveRoomDTO{
			RoomID:          room.Name,
			RoomType:        string(roomType),
			ReferenceID:     refID,
			NumParticipants: room.NumParticipants,
			MaxParticipants: room.MaxParticipants,
			Uptime:          uptime,
		})
	}

	config := hubshell.HubConfig{
		BaseURL:       "/support",
		Key:           "rooms",
		Title:         "Live Rooms",
		ActionLabel:   "Refresh",
		ActionURL:     "/support/rooms",
		ActionTrigger: "#content-area",
		ActionPushURL: true,
		Description:   "Monitor and manage active video conferencing sessions.",
		Content:       support.ActiveRoomsTable(activeRooms),
		Guide: cards.PageGuide(
			"Monitoring Live Rooms",
			"This page shows all active sessions across the platform in real-time.",
			[]string{
				"Monitor participant limits and meeting durations.",
				"Click 'Monitor' to see who is in the room and resolve live disputes.",
				"Do not forcibly close rooms unless a TOS violation is confirmed.",
			},
			"guide-live-rooms",
		),
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, hubshell.HubShell(r, config, support.SupportHubTabs(profile)))
}

// RoomDetails handles fetching and displaying deep details for a specific LiveKit room
func (h *SupportHandler) RoomDetails(w http.ResponseWriter, r *http.Request) {
	roomName := stringutil.SanitizePlain(r.PathValue("room_name"))

	roomInfo, err := h.meetingService.GetRoomByName(r.Context(), roomName)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to get room details",
			Details: map[string]string{
				"error":     err.Error(),
				"room_name": roomName,
			},
		})

		htmlutil.RenderHTMXError(w, r, "Failed to fetch room details", http.StatusInternalServerError)
		return
	}

	participants, err := h.meetingService.GetRoomParticipants(r.Context(), roomName)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Failed to fetch participants", http.StatusInternalServerError)
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to get room participants",
			Details: map[string]string{
				"error":     err.Error(),
				"room_name": roomName,
			},
		})

		return
	}

	roomType, refID, _ := meetings.ParseRoomID(roomName)
	creationTime := time.Unix(roomInfo.CreationTime, 0)
	uptime := time.Since(creationTime)

	viewData := support.RoomDetailViewData{
		Room: support.ActiveRoomDTO{
			RoomID:          roomInfo.Name,
			RoomType:        string(roomType),
			ReferenceID:     refID,
			NumParticipants: roomInfo.NumParticipants,
			MaxParticipants: roomInfo.MaxParticipants,
			Uptime:          uptime,
		},
		CreatedAt:    creationTime,
		Participants: make([]support.ParticipantDTO, 0, len(participants)),
	}

	for _, p := range participants {
		viewData.Participants = append(viewData.Participants, support.ParticipantDTO{
			Identity: p.Identity,
			Name:     p.Name,
			JoinedAt: time.Unix(p.JoinedAt, 0),
		})
	}

	htmlutil.RenderComponent(w, r, nil, support.RoomDetail(viewData))
}

// TerminateRoom handles the form submission to forcibly close a LiveKit room
func (h *SupportHandler) TerminateRoom(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrAuthRequired.Error(), http.StatusUnauthorized)
		return
	}

	roomName := r.PathValue("room_name")
	roomType, refID, _ := meetings.ParseRoomID(roomName)
	refIDUUID, err := uuid.Parse(refID)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Room not found", http.StatusBadRequest)
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to parse room id",
			Details: map[string]string{
				"error":      err.Error(),
				"room_name":  roomName,
				"roome_type": string(roomType),
				"room_id":    refID,
			},
		})

		return
	}

	f, err := form.New(r)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid form submission", http.StatusBadRequest)
		return
	}

	reason := f.Get("reason")
	notes := f.Get("notes")

	f.Required("reason", "notes")
	f.MinLength("notes", 5)
	f.MaxLength("notes", 200)

	if !f.Valid() {
		htmlutil.RenderHTMXError(w, r, "Failed validation checks", http.StatusBadRequest)
		return
	}

	details := map[string]string{
		"message":   "support admin forcibly terminated livekit room",
		"room_name": roomName,
		"reason":    reason,
		"notes":     notes,
	}

	audit.LogAction(h.service.distributor, database.MessagingAuditActionTypeSessionFinished, uuid.NullUUID{UUID: refIDUUID, Valid: true}, details, r, h.service.logger, user.UserID)

	err = h.meetingService.EndRoom(r.Context(), roomName)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to terminate room via livekit client",
			Details: map[string]string{
				"error":     err.Error(),
				"room_name": roomName,
			},
		})

		htmlutil.RenderHTMXError(w, r, "Failed to terminate the room. It may have already ended.", http.StatusInternalServerError)
		return
	}

	h.service.sessionManager.Put(r.Context(), "success", "Room successfully terminated.")

	htmlutil.HtmxRedirect(w, r, "/support/rooms")
}

func (h *SupportHandler) ManageFinances(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrAuthRequired.Error(), http.StatusUnauthorized)
		return
	}

	profile, found := h.getStaffProfile(r.Context(), user.UserID)
	if !found || !profile.CanRefundPayments {
		htmlutil.RenderHTMXError(w, r, "Unauthorized: You do not have permission to access financial records.", http.StatusForbidden)

		return
	}

	cursor := r.URL.Query().Get("cursor")
	sub := r.URL.Query().Get("sub")
	if sub == "" {
		sub = "payments"
	}

	filter := support.FinanceFilter{
		Search: r.URL.Query().Get("search"),
		Status: r.URL.Query().Get("status"),
	}

	var txRes *support.FinanceTransactionsResult
	var wsRes *support.FinanceWithdrawalsResult
	var err error

	config := hubshell.HubConfig{
		BaseURL:          "/support",
		Key:              "finances",
		ActionTrigger:    "#content-area",
		SecondaryActions: support.FinanceSearch(sub, filter),
	}

	if sub == "payments" {
		txRes, err = h.service.GetFinanceTransactions(r.Context(), cursor, filter)
		config.ActionLabel = "Payouts"
		config.Title = "Payments"
		config.Description = "Monitor incoming revenue and escrow deposits."
		config.ActionURL = "/support/finances?sub=payouts"
		config.ActionPushURL = true
		config.Guide = cards.PageGuide(
			"Platform Payments",
			"Monitor incoming revenue and escrow deposits from students.",
			[]string{
				"Paid status indicates funds are secured in escrow.",
				"Check Provider Ref for external payment gateway reconciliation.",
				"Failed payments usually require student intervention.",
			},
			"guide-payments",
		)
	} else {
		wsRes, err = h.service.GetFinanceWithdrawals(r.Context(), cursor, filter)
		config.ActionLabel = "Payments"
		config.Title = "Payouts"
		config.Description = "Manage withdrawal requests."
		config.ActionURL = "/support/finances?sub=payments"
		config.ActionPushURL = true
		config.Guide = cards.PageGuide(
			"Tutor Payouts",
			"Track and manage withdrawal requests from tutor wallets to their personal accounts.",
			[]string{
				"Pending withdrawals may require batch processing.",
				"Verify account numbers manually if a 'Failed' status occurs.",
				"Completed status confirms funds have left the platform wallet.",
			},
			"guide-payouts",
		)
	}

	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "finance fetch failed",
			Details: map[string]string{"error": err.Error(), "sub": sub},
		})
	}

	config.Content = support.FinanceMonitor(txRes, wsRes, sub, filter)

	htmlutil.RenderComponent(w, r, h.service.sessionManager, hubshell.HubShell(r, config, support.SupportHubTabs(profile)))
}

// GetTransactionDetails handles the drawer view for a specific payment
func (h *SupportHandler) GetTransactionDetails(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid Transaction ID")
		return
	}

	detail, err := h.service.GetTransactionDetail(r.Context(), id)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to fetch tx detail",
			Details: map[string]string{"id": id.String(), "error": err.Error()},
		})
		return
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, support.TransactionDetailDrawer(detail))
}

// GetWithdrawalDetails handles the drawer view for a specific payout request
func (h *SupportHandler) GetWithdrawalDetails(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid Withdrawal ID")
		return
	}

	detail, err := h.service.GetWithdrawalDetail(r.Context(), id)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to fetch withdrawal detail",
			Details: map[string]string{"id": id.String(), "error": err.Error()},
		})
		return
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, support.WithdrawalDetailDrawer(detail))
}

func (h *SupportHandler) RevealPayoutAccount(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
	withdrawalID, err := uuid.Parse(idStr)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid withdrawal selected", http.StatusBadRequest)
		return
	}

	withdrawal, err := h.service.GetWithdrawalDetail(r.Context(), withdrawalID)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to fetch withdrawal for reveal",
			Details: map[string]string{"error": err.Error(), "id": idStr},
		})
		htmlutil.RenderHTMXError(w, r, "Withdrawal not found", http.StatusNotFound)
		return
	}

	decryptedAccount, err := securityutils.DecryptSymmetric(withdrawal.DestinationAccount)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to decrypt withdrawal destination account",
			Details: map[string]string{"error": err.Error(), "id": idStr},
		})
		http.Error(w, "Failed to decrypt account", http.StatusInternalServerError)
		return
	}

	htmlutil.RenderComponent(w, r, nil, support.RevealedAccount(decryptedAccount))
}

func (h *SupportHandler) GetFreezeModal(w http.ResponseWriter, r *http.Request) {
	userID := r.PathValue("id")
	modal := support.ActionConfirmationModal(
		"Confirm Freeze",
		"This will immediately block all outgoing transactions for this user. Use this if you suspect fraud or account compromise.",
		"/support/users/"+userID+"/freeze",
		"Freeze Account",
		"btn-error",
	)
	htmlutil.RenderComponent(w, r, h.service.sessionManager, modal)
}

func (h *SupportHandler) GetUnfreezeModal(w http.ResponseWriter, r *http.Request) {
	userID := r.PathValue("id")
	modal := support.ActionConfirmationModal(
		"Restore Access",
		"Are you sure you want to unfreeze this account? The user will regain the ability to withdraw funds.",
		"/support/users/"+userID+"/unfreeze",
		"Unfreeze Now",
		"btn-indigo",
	)
	htmlutil.RenderComponent(w, r, h.service.sessionManager, modal)
}

func (h *SupportHandler) PostFreezeUser(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid User ID")
		return
	}

	if err := h.service.ToggleUserFreeze(r, targetID, true); err != nil {
		if errors.Is(err, errutil.ErrNotPermitted) {
			errutil.UnauthorisedResponse(w)
		} else {
			errutil.BadServerErrResponse(w, "Freeze operation failed")
		}

		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to freeze user wallet account freeze status",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		return
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, support.FreezeAccountButton(targetID.String(), true))
}

func (h *SupportHandler) PostUnfreezeUser(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid User ID")
		return
	}

	if err := h.service.ToggleUserFreeze(r, targetID, false); err != nil {
		if errors.Is(err, errutil.ErrNotPermitted) {
			errutil.UnauthorisedResponse(w)
		} else {
			errutil.BadServerErrResponse(w, "Unfreeze operation failed")
		}

		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to unfreeze user wallet account freeze status",
			Details: map[string]string{
				"error": err.Error(),
			},
		})

		return
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, support.FreezeAccountButton(targetID.String(), false))
}

// ManageClasses handles the cursor-paginated classes monitoring tab
func (h *SupportHandler) ManageClasses(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrAuthRequired.Error(), http.StatusUnauthorized)
		return
	}

	profile, found := h.getStaffProfile(r.Context(), user.UserID)
	if !found || !profile.CanRefundPayments {
		htmlutil.RenderHTMXError(w, r, "Unauthorized: You do not have permission to access classes.", http.StatusForbidden)

		return
	}

	cursor := r.URL.Query().Get("cursor")
	filter := support.ClassesFilter{
		Search: r.URL.Query().Get("search"),
		Status: r.URL.Query().Get("status"),
	}

	result, err := h.service.GetClasses(r.Context(), cursor, filter)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to load classes monitor data",
			Details: map[string]string{"error": err.Error()},
		})
		htmlutil.RenderHTMXError(w, r, "Failed to get class", http.StatusInternalServerError)
		return
	}

	if cursor != "" && r.Header.Get("HX-Request") == "true" {
		htmlutil.RenderComponent(w, r, h.service.sessionManager, support.ClassesRows(result.Classes, result.NextCursor, filter))
		return
	}

	config := hubshell.HubConfig{
		BaseURL:          "/support",
		Key:              "classes",
		Title:            "Class Monitor",
		Description:      "Monitor active group classes, enrollments, and revenue metrics.",
		ActionTrigger:    "#content-area",
		SecondaryActions: support.ClassesSearch(filter),
		Content:          support.ClassesTable(result.Classes, result.NextCursor, filter),
		Guide: cards.PageGuide(
			"Class Monitoring",
			"Keep track of platform-wide group tutoring sessions.",
			[]string{
				"Monitor enrollment limits to identify highly demanded subjects.",
				"Check current vs potential revenue per class.",
			},
			"guide-classes",
		),
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, hubshell.HubShell(r, config, support.SupportHubTabs(profile)))
}

func (h *SupportHandler) ManageBookings(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrAuthRequired.Error(), http.StatusUnauthorized)
		return
	}

	profile, found := h.getStaffProfile(r.Context(), user.UserID)
	if !found || !profile.CanRefundPayments {
		htmlutil.RenderHTMXError(w, r, "Unauthorized: You do not have permission to access bookings.", http.StatusForbidden)

		return
	}

	cursor := r.URL.Query().Get("cursor")
	filter := support.BookingFilter{
		Search: r.URL.Query().Get("search"),
		Status: r.URL.Query().Get("status"),
	}

	res, err := h.service.GetBookings(r.Context(), cursor, filter)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to load bookings",
			Details: map[string]string{"error": err.Error()},
		})
		htmlutil.RenderHTMXError(w, r, "Failed to get bookings", http.StatusInternalServerError)

		return
	}

	if cursor != "" && r.Header.Get("HX-Request") == "true" {
		htmlutil.RenderComponent(w, r, h.service.sessionManager, support.BookingsRows(res.Bookings, res.NextCursor, filter))
		return
	}

	config := hubshell.HubConfig{
		BaseURL:          "/support",
		Key:              "bookings",
		Title:            "Booking Monitor",
		Description:      "Monitor 1-on-1 private tutoring sessions and schedules.",
		SecondaryActions: support.BookingSearch(filter),
		Content:          support.BookingsTable(res.Bookings, res.NextCursor, filter),
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, hubshell.HubShell(r, config, support.SupportHubTabs(profile)))
}

// ManageAssignments handles the cursor-paginated assignments tracking tab
func (h *SupportHandler) ManageAssignments(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrAuthRequired.Error(), http.StatusUnauthorized)
		return
	}

	profile, found := h.getStaffProfile(r.Context(), user.UserID)
	if !found || !profile.CanRefundPayments {
		htmlutil.RenderHTMXError(w, r, "Unauthorized: You do not have permission to access assignments.", http.StatusForbidden)

		return
	}

	cursor := r.URL.Query().Get("cursor")
	filter := support.AssignmentFilter{
		Search: r.URL.Query().Get("search"),
		Status: r.URL.Query().Get("status"),
	}

	result, err := h.service.GetAssignments(r.Context(), cursor, filter)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to load assignments data",
			Details: map[string]string{"error": err.Error()},
		})
		errutil.BadServerErrResponse(w, "Failed to load assignments")
		return
	}

	if cursor != "" && r.Header.Get("HX-Request") == "true" {
		htmlutil.RenderComponent(w, r, h.service.sessionManager, support.AssignmentsRows(result.Assignments, result.NextCursor, filter))
		return
	}

	config := hubshell.HubConfig{
		BaseURL:          "/support",
		Key:              "assignments",
		Title:            "Assignments",
		Description:      "Track open requests, active claims, and completed assignments.",
		ActionTrigger:    "#content-area",
		SecondaryActions: support.AssignmentSearch(filter),
		Content:          support.AssignmentsTable(result.Assignments, result.NextCursor, filter),
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, hubshell.HubShell(r, config, support.SupportHubTabs(profile)))
}

// ManageDisputes handles the primary disputes tab, handling filters and cursor.
func (h *SupportHandler) ManageDisputes(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrAuthRequired.Error(), http.StatusUnauthorized)
		return
	}

	profile, found := h.getStaffProfile(r.Context(), user.UserID)
	if !found || !profile.CanSettleDisputes {
		htmlutil.RenderHTMXError(w, r, "Unauthorized: You do not have permission to manage disputes.", http.StatusForbidden)
		return
	}

	cursor := r.URL.Query().Get("cursor")
	filter := support.DisputeFilter{
		Status:     database.SupportDisputeStatus(r.URL.Query().Get("status")),
		TargetType: database.SupportDisputeTargetType(r.URL.Query().Get("target_type")),
	}

	result, err := h.service.GetDisputes(r.Context(), cursor, filter)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed retrieve disputes",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		htmlutil.RenderHTMXError(w, r, "Failed to load disputes", http.StatusInternalServerError)
		return
	}

	if cursor != "" && r.Header.Get("HX-Request") == "true" {
		htmlutil.RenderComponent(w, r, h.service.sessionManager, support.DisputesRows(result.Disputes, result.NextCursor))
		return
	}

	config := hubshell.HubConfig{
		BaseURL:          "/support",
		Key:              "disputes",
		Title:            "Disputes",
		Description:      "Resolve platform conflicts, issue refunds, and moderate interactions.",
		SecondaryActions: support.DisputeSearch(filter),
		Content:          support.DisputesTable(result.Disputes, result.NextCursor),
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, hubshell.HubShell(r, config, support.SupportHubTabs(profile)))
}

// GetDisputeDetail renders the dispute management view.
func (h *SupportHandler) GetDisputeDetail(w http.ResponseWriter, r *http.Request) {
	disputeID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid Dispute ID")
		return
	}

	detail, err := h.service.GetDisputeDetail(r.Context(), disputeID)
	if err != nil {
		errutil.BadServerErrResponse(w, "Failed to load dispute details")
		return
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, support.DisputeDetail(detail, nil))
}

func (h *SupportHandler) ResolveDispute(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok || (user.Role != string(database.IdentityUserRoleSupport) && user.Role != string(database.IdentityUserRoleAdmin)) {
		htmlutil.RenderHTMXError(w, r, errutil.ErrAuthRequired.Error(), http.StatusUnauthorized)
		return
	}

	disputeID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid Dispute ID")
		return
	}

	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid form data")
		return
	}

	f.Required("status", "resolution_notes", "version")
	version := f.GetInt("version")
	refundAmount := f.Get("refund_amount")
	status := f.Get("status")

	detail, err := h.service.GetDisputeDetail(r.Context(), disputeID)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Dispute not found", http.StatusNotFound)
		return
	}

	isRefundStatus := status == string(database.SupportDisputeStatusResolvedRefund) || status == string(database.SupportDisputeStatusResolvedPartial)

	if isRefundStatus && refundAmount == "" {
		f.Validator.AddError("refund_amount", "Refund amount is required")
	}

	if refundAmount != "" {
		refundVal, _ := stringutil.ConvertStringToFloat(refundAmount)
		priceVal, _ := stringutil.ConvertStringToFloat(detail.TargetPrice)

		if refundVal > priceVal {
			f.Validator.AddError("refund_amount", fmt.Sprintf("Refund cannot exceed the target price of %s", stringutil.FormatMoney(detail.TargetPrice, money.MWK)))
		} else if refundVal <= 0 && isRefundStatus {
			f.Validator.AddError("refund_amount", "Refund amount must be greater than zero")
		}
	}

	if !f.Valid() {
		htmlutil.RenderComponent(w, r, nil, support.DisputeDetail(detail, f))
		return
	}

	err = h.service.ResolveDispute(r.Context(), r, user.UserID, database.ResolveDisputeParams{
		DisputeID:       disputeID,
		Status:          database.SupportDisputeStatus(status),
		ResolutionNotes: sql.NullString{String: f.Get("resolution_notes"), Valid: true},
		RefundAmount:    sql.NullString{String: refundAmount, Valid: refundAmount != "" && refundAmount != "0"},
		Version:         int32(version),
	})
	if err != nil {
		if errors.Is(err, errutil.ErrEditConflict) {
			latestDispute, fetchErr := h.service.GetDisputeDetail(r.Context(), disputeID)
			if fetchErr != nil {
				htmlutil.RenderHTMXError(w, r, "Conflict occurred, and failed to fetch latest state.", http.StatusInternalServerError)
				return
			}
			htmlutil.RenderComponent(w, r, nil, support.ResolveConflictModal(latestDispute))
			return
		}

		errutil.LogError(h.service.logger, errutil.LogDetails{Message: "failed to resolve dispute", Details: map[string]string{
			"error":      err.Error(),
			"actor_id":   user.UserID.String(),
			"actor_role": user.Role,
		}})

		htmlutil.RenderHTMXError(w, r, "Failed to resolve dispute.", http.StatusInternalServerError)
		return
	}

	h.service.sessionManager.Put(r.Context(), "flash", "Dispute resolved successfully")
	h.service.sessionManager.Put(r.Context(), "flash_type", "success")

	htmlutil.HtmxRedirect(w, r, "/support/disputes")
}

// ManageTickets handles the primary support inbox tab, handling filters and cursor.
func (h *SupportHandler) ManageTickets(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		htmlutil.RenderHTMXError(w, r, errutil.ErrAuthRequired.Error(), http.StatusUnauthorized)
		return
	}

	profile, found := h.getStaffProfile(r.Context(), user.UserID)
	if !found {
		htmlutil.RenderHTMXError(w, r, "Unauthorized: You do not have permission to access tickets.", http.StatusForbidden)

		return
	}

	cursorStr := r.URL.Query().Get("cursor")
	statusFilter := r.URL.Query().Get("status")

	result, err := h.service.GetTickets(r.Context(), cursorStr, statusFilter)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Failed to load messages", http.StatusInternalServerError)

		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to load tickets",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		return
	}

	if cursorStr != "" && r.Header.Get("HX-Request") == "true" {
		htmlutil.RenderComponent(w, r, h.service.sessionManager, support.TicketsRows(result.Tickets, result.NextCursor))
		return
	}

	config := hubshell.HubConfig{
		BaseURL:          "/support",
		Key:              "tickets",
		Title:            "Support Inbox",
		Description:      "Read and respond to user inquiries from the public contact form.",
		SecondaryActions: support.TicketSearch(database.SupportTicketStatus(statusFilter)),
		Content:          support.TicketsTable(result.Tickets, result.NextCursor),
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, hubshell.HubShell(r, config, support.SupportHubTabs(profile)))
}

// GetTicketDetail renders a single message and auto-marks it as read if it's new.
func (h *SupportHandler) GetTicketDetail(w http.ResponseWriter, r *http.Request) {
	ticketID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Wrong ticket selection", http.StatusBadRequest)
		return
	}

	ticket, err := h.service.GetTicketDetail(r.Context(), ticketID)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Message not found", http.StatusNotFound)
		return
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, support.TicketDetail(ticket))
}

// UpdateTicketStatus processes explicit manual state transitions.
func (h *SupportHandler) UpdateTicketStatus(w http.ResponseWriter, r *http.Request) {
	ticketID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid Ticket ID")
		return
	}

	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid form data")
		return
	}

	status := f.Get("status")

	err = h.service.UpdateTicketStatus(r.Context(), ticketID, status)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Failed to update status", http.StatusInternalServerError)
		return
	}

	h.service.sessionManager.Put(r.Context(), "flash", "Support ticket status updated")
	h.service.sessionManager.Put(r.Context(), "flash_type", "success")

	htmlutil.HtmxRedirect(w, r, fmt.Sprintf("/support/tickets/%s", ticketID))
}
