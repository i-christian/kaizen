// Package router handles application url routing
package router

import (
	"expvar"
	"net/http"

	"qlikrasen/frontend"
	"qlikrasen/internal/assignments"
	"qlikrasen/internal/finance/payments"
	"qlikrasen/internal/finance/wallet"
	"qlikrasen/internal/identity/admin"
	"qlikrasen/internal/identity/auth"
	"qlikrasen/internal/identity/settings"
	"qlikrasen/internal/identity/student"
	"qlikrasen/internal/identity/support"
	"qlikrasen/internal/identity/tutor"
	"qlikrasen/internal/marketplace"
	"qlikrasen/internal/media"
	"qlikrasen/internal/messaging/chat"
	"qlikrasen/internal/messaging/disputes"
	"qlikrasen/internal/messaging/meetings"
	"qlikrasen/internal/messaging/notifications"
	"qlikrasen/internal/messaging/reviews"
	"qlikrasen/internal/middlewares"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/monitor"
	"qlikrasen/internal/public"
	"qlikrasen/internal/tutoring"

	"github.com/alexedwards/scs/v2"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
)

type RoutesConfig struct {
	SessionManager *scs.SessionManager
	Domain         string
	Rps            float64
	Burst          int
	LimiterEnabled bool
	AppMonitor     *monitor.AppMonitor
}

func RegisterRoutes(config *RoutesConfig, pH *public.PublicHandler, aH *auth.AuthHandler, adminH *admin.AdminHandler, supportH *support.SupportHandler, sH *settings.SettingsHandler, revH *reviews.ReviewHandler, dispH *disputes.DisputeHandler, nH *notifications.NotificationHandler, chatH *chat.ChatHandler, meetH *meetings.MeetingHandler, mediaH *media.MediaHandler, walletH *wallet.WalletHandler, payH *payments.PaymentHandler, tutorH *tutor.TutorHandler, studH *student.StudentHandler, tutoringH *tutoring.TutoringHandler, marketplaceH *marketplace.MarketplaceHandler, assignH *assignments.AssignmentHandler) http.Handler {
	r := chi.NewRouter()

	// Global middlewares
	r.Use(middleware.CleanPath)
	r.Use(middleware.RealIP)
	r.Use(middleware.RequestID)
	r.Use(middleware.Logger)
	r.Use(middleware.Compress(5, "text/html", "text/css"))
	r.Use(middleware.Recoverer)

	if config.AppMonitor != nil {
		r.Use(config.AppMonitor.Middleware)
	}

	r.Use(middlewares.RateLimit(config.Rps, config.Burst, config.LimiterEnabled))
	r.Use(config.SessionManager.LoadAndSave)
	authMw := middlewares.NewAuthMiddleware(config.SessionManager)
	r.Use(authMw.Authenticate)

	// CORS setup
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{config.Domain},
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS", "PATCH"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type"},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	// Static file server
	fileServer := http.FileServer(http.FS(frontend.Files))
	r.Handle("/assets/*", fileServer)

	r.NotFound(htmlutil.Render404ErrorPage)
	r.MethodNotAllowed(htmlutil.Render403ErrorPage)
	r.Handle("/debug/vars", expvar.Handler())

	r.Route("/", func(r chi.Router) {
		r.Get("/", pH.HomePage)
		r.Get("/contact", pH.ContactPage)
		r.Post("/contact", pH.SubmitContact)
		r.Get("/terms", pH.TermsPage)
		r.Get("/privacy", pH.PrivacyPage)
		r.Get("/faq", pH.FaqPage)
		r.Get("/account-blocked", htmlutil.RenderBlockedPage)
		r.Get("/account-deleted", htmlutil.RenderDeletedPage)

		r.Group(func(r chi.Router) {
			r.Use(authMw.RedirectIfAuthenticated)

			r.Get("/login", aH.LoginPage)
			r.Post("/login", aH.Login)

			r.Post("/auth/validate-username", aH.ValidateUsername)
			r.Get("/register", aH.SignupPage)
			r.Post("/register", aH.Signup)

			r.Get("/auth/google/login", aH.GoogleLogin)
			r.Get("/auth/google/callback", aH.GoogleCallback)

			r.Get("/register/google/complete", aH.GoogleCompleteProfilePage)
			r.Post("/register/google/complete", aH.GoogleCompleteProfile)

			r.Get("/auth/role-fields", aH.GetRoleFields)
		})

		r.Get("/verify-email", aH.VerifyEmailHandler)
		r.Get("/verify-email-change", sH.VerifyEmailChangeHandler)

		r.Get("/resend-verification", aH.ResendVerificationPage)
		r.Post("/resend-verification", aH.PostResendVerification)

		r.Get("/forgot-password", aH.ForgotPasswordPage)
		r.Post("/forgot-password", aH.PostForgotPassword)

		r.Get("/reset-password", aH.ResetPasswordPage)
		r.Post("/reset-password", aH.PostResetPassword)

		r.Post("/api/v1/payments/webhook", payH.HandlePaymentWebhook)
	})

	r.Group(func(r chi.Router) {
		r.Use(authMw.RequireAuth)
		r.Get("/verify-email-pending", aH.VerifyEmailPendingPage)
	})

	// AUTHENTICATED USER ROUTES
	r.Group(func(r chi.Router) {
		r.Use(authMw.RequireAuth)

		r.Get("/logout/confirm", aH.LogoutConfirmHandler)
		r.Post("/logout", aH.Logout)
	})

	// Dashboards
	r.Route("/dashboard", func(r chi.Router) {
		r.Use(authMw.RequireAuth)
		r.Route("/admin", func(r chi.Router) {
			r.Use(authMw.RequireRoles("admin"))
			r.Use(authMw.RequireActivatedUser)

			r.Get("/", adminH.AdminDashboard)
		})

		r.Route("/support", func(r chi.Router) {
			r.Use(authMw.RequireRoles("support"))
			r.Use(authMw.RequireActivatedUser)

			r.Get("/", supportH.Dashboard)
		})

		r.Route("/tutor", func(r chi.Router) {
			r.Use(authMw.RequireRoles("tutor"))
			r.Use(authMw.RequireActivatedUser)

			r.Get("/", tutorH.Dashboard)
		})

		r.Route("/student", func(r chi.Router) {
			r.Use(authMw.RequireRoles("student"))

			r.Get("/", studH.Dashboard)
		})
	})

	// MANAGEMENT (ADMIN)
	r.Route("/admin", func(r chi.Router) {
		r.Use(authMw.RequireAuth)
		r.Use(authMw.RequireActivatedUser)
		r.Use(authMw.RequireRoles("admin"))

		r.Route("/users", func(r chi.Router) {
			r.Get("/", adminH.ManageUsers)
			r.Get("/create-support", adminH.CreateSupportForm)
			r.Post("/create-support", adminH.CreateSupport)

			r.Get("/{id}/edit", adminH.EditUserForm)
			r.Put("/{id}/edit", adminH.UpdateUser)

			r.Put("/block/{id}/{action}", adminH.ToggleBlockUser)

			r.Get("/{id}/delete", adminH.DeleteUserForm)
			r.Delete("/{id}/delete", adminH.DeleteUser)
		})

		r.Get("/system", adminH.SystemHub)
		r.Route("/subjects", func(r chi.Router) {
			r.Get("/", adminH.ManageSubjects)
			r.Get("/create", adminH.CreateSubjectForm)
			r.Post("/create", adminH.CreateSubject)
			r.Get("/{id}/edit", adminH.EditSubjectForm)
			r.Put("/{id}/edit", adminH.UpdateSubject)
			r.Get("/{id}/delete", adminH.ConfirmDeleteSubject)
			r.Delete("/{id}/delete", adminH.DeleteSubject)

			r.Get("/{id}/variants", adminH.ManageSubjectVariants)
			r.Get("/{id}/variants/new", adminH.CreateVariantModal)
			r.Post("/{id}/variants/new", adminH.CreateVariant)
			r.Get("/{id}/variants/{variantID}/edit", adminH.EditVariantModal)
			r.Put("/{id}/variants/{variantID}", adminH.UpdateVariant)
			r.Get("/{id}/variants/{variantID}", adminH.ConfirmDeleteVariant)
			r.Delete("/{id}/variants/{variantID}", adminH.DeleteVariant)
		})

		r.Route("/settings", func(r chi.Router) {
			r.Get("/", adminH.ManageSettings)
			r.Post("/confirm", adminH.ConfirmSettingsUpdate)
			r.Put("/", adminH.UpdateSettings)
		})

		r.Route("/permissions", func(r chi.Router) {
			r.Get("/", adminH.ManagePermissions)
			r.Get("/{id}/edit", adminH.EditPermissionsForm)
			r.Put("/{id}", adminH.UpdatePermissions)
		})

		r.Get("/audit-logs", adminH.ShowSystemLogs)
		r.Route("/queue", func(r chi.Router) {
			r.Get("/tasks", adminH.ShowQueueTasks)
			r.Get("/tasks/{id}/retry", adminH.ConfirmRetryQueueTask)
			r.Post("/tasks/{id}/retry", adminH.RetryQueueTask)

			r.Get("/crons", adminH.ShowQueueCrons)
		})
	})

	r.Route("/support", func(r chi.Router) {
		r.Use(authMw.RequireAuth)
		r.Use(authMw.RequireActivatedUser)
		r.Use(authMw.RequireRoles("support"))

		r.Get("/ops", supportH.SupportOps)
		r.Get("/verifications", supportH.ManageVerifications)

		r.Route("/rooms", func(r chi.Router) {
			r.Get("/", supportH.ManageRooms)
			r.Get("/{room_name}", supportH.RoomDetails)
			r.Post("/{room_name}/terminate", supportH.TerminateRoom)
		})

		r.Route("/finances", func(r chi.Router) {
			r.Get("/", supportH.ManageFinances)
			r.Get("/payments/{id}", supportH.GetTransactionDetails)
			r.Get("/payouts/{id}", supportH.GetWithdrawalDetails)
			r.Get("/payouts/{id}/reveal", supportH.RevealPayoutAccount)
		})

		r.Route("/tickets", func(r chi.Router) {
			r.Get("/", supportH.ManageTickets)
			r.Get("/{id}", supportH.GetTicketDetail)
			r.Post("/{id}/status", supportH.UpdateTicketStatus)
		})

		r.Route("/disputes", func(r chi.Router) {
			r.Get("/", supportH.ManageDisputes)
			r.Get("/{id}", supportH.GetDisputeDetail)
			r.Post("/{id}/resolve", supportH.ResolveDispute)
		})

		r.Route("/users/{id}", func(r chi.Router) {
			r.Get("/freeze/modal", supportH.GetFreezeModal)
			r.Get("/unfreeze/modal", supportH.GetUnfreezeModal)
			r.Post("/freeze", supportH.PostFreezeUser)
			r.Post("/unfreeze", supportH.PostUnfreezeUser)
		})

		r.Route("/tutors", func(r chi.Router) {
			r.Get("/{id}", supportH.ReviewTutor)
			r.Get("/reject-subject/{id}/modal", supportH.GetRejectSubjectModal)
			r.Post("/approve-subject/{variant_id}", supportH.ApproveSubject)
			r.Post("/reject-subject/{variant_id}", supportH.RejectSubject)

			r.Post("/approve-document/{qualification_id}", supportH.ApproveDocument)
			r.Get("/reject-document/{id}/modal", supportH.GetRejectDocumentModal)
			r.Post("/reject-document/{qualification_id}", supportH.RejectDocument)
			r.Get("/reject/{id}/modal", supportH.RejectTutorModal)
			r.Post("/reject/{id}", supportH.RejectTutor)
			r.Post("/finalize/{id}", supportH.FinalizeTutor)
		})

		r.Route("/marketplace", func(r chi.Router) {
			r.Get("/", marketplaceH.ManageMarketplace)
			r.Get("/preview/{id}", marketplaceH.ReviewProductDetail)
			r.Get("/reject/{id}/modal", marketplaceH.GetRejectProductModal)
			r.Post("/reject/{id}", marketplaceH.RejectProduct)
			r.Post("/approve/{id}", marketplaceH.ApproveProduct)

			r.Get("/unlist/{id}/modal", marketplaceH.GetUnlistProductModal)
			r.Post("/unlist/{id}", marketplaceH.UnlistProduct)
			r.Get("/relist/{id}/modal", marketplaceH.GetRelistProductModal)
			r.Post("/relist/{id}", marketplaceH.RelistProduct)
		})

		r.Get("/classes", supportH.ManageClasses)
		r.Get("/assignments", supportH.ManageAssignments)
		r.Get("/bookings", supportH.ManageBookings)
	})

	r.Route("/student", func(r chi.Router) {
		r.Use(authMw.RequireAuth)
		r.Use(authMw.RequireRoles("student"))

		r.Get("/", studH.Dashboard)
		r.Get("/learning", studH.StudentLearning)
		r.Get("/schedule", tutoringH.ViewStudentSchedule)

		r.Route("/bookings", func(r chi.Router) {
			r.Post("/", tutoringH.HandleCreateBooking)
			r.Get("/cancel-modal", tutoringH.ShowStudentCancelBooking)
			r.Put("/{id}", tutoringH.CancelBooking)
			r.Get("/delete-modal", tutoringH.ShowDeleteBookingModal)
			r.Delete("/{id}/delete-booking", tutoringH.DeleteBooking)
			r.Get("/{id}/workspace", tutoringH.ShowBookingWorkspace)
			r.Post("/{id}/upload", tutoringH.UploadBookingFile)
			r.Get("/{id}/attachments/{file_id}/delete-modal", tutoringH.ShowBookingFileDeleteModal)
			r.Delete("/{id}/attachments/{file_id}", tutoringH.DeleteBookingFile)
		})

		r.Get("/tutor/{id}/slots", tutoringH.GetAvailableSlots)
		r.Get("/booking/durations", tutoringH.GetDurations)
		r.Get("/booking/{id}", tutoringH.ShowBookingRequestForm)
		r.Get("/sessions/{id}/join", tutoringH.JoinSession)

		r.Route("/requests", func(r chi.Router) {
			r.Get("/", assignH.ListStudentAssignments)
			r.Get("/new", assignH.NewRequestPage)
			r.Post("/estimate", assignH.GetPriceEstimate)
			r.Post("/", assignH.CreateRequest)
			r.Get("/{id}", assignH.ViewDetails)
			r.Post("/{request_id}/upload", assignH.UploadInstruction)
			r.Delete("/{id}/attachments/{file_id}", assignH.RemoveAttachment)
			r.Post("/{request_id}/publish", assignH.PublishRequest)
			r.Get("/{id}/edit", assignH.EditRequestPage)
			r.Put("/{id}/edit", assignH.UpdateRequest)
			r.Get("/cancel-modal", assignH.ShowCancelModal)
			r.Delete("/{id}", assignH.CancelRequest)
			r.Post("/{id}/terminate", assignH.TerminateAssignment)
			r.Get("/terminate-modal", assignH.ShowTerminateModal)
		})

		r.Route("/classes", func(r chi.Router) {
			r.Get("/", tutoringH.ManageStudentClasses)

			r.Post("/{id}/enroll", tutoringH.EnrollInClass)
			r.Get("/{id}/reenroll-modal", tutoringH.ShowReEnrollModal)
			r.Put("/{id}/reenroll", tutoringH.ReEnrollIntoClass)
			r.Get("/{enroll_id}/unenroll-modal", tutoringH.ShowUnenrollModal)
			r.Put("/{enroll_id}/unenroll", tutoringH.UnenrollFromClass)

			r.Get("/{id}/sessions", tutoringH.ShowStudentClassSessions)
			r.Get("/sessions/{sessionID}/join", tutoringH.JoinGroupClassSession)
			r.Get("/sessions/{id}/workspace", tutoringH.ShowGroupSessionWorkspace)
		})

		r.Route("/library", func(r chi.Router) {
			r.Get("/", marketplaceH.UserLibraryHub)
			r.Get("/{id}", marketplaceH.ViewLibraryResource)
		})
	})

	r.Route("/tutor", func(r chi.Router) {
		r.Use(authMw.RequireAuth)
		r.Use(authMw.RequireActivatedUser)
		r.Use(authMw.RequireRoles("tutor"))

		r.Route("/subjects", func(r chi.Router) {
			r.Get("/search", tutorH.SearchSubjects)
			r.Get("/add/{id}", tutorH.AddSubjectTag)
		})

		r.Route("/apply", func(r chi.Router) {
			r.Get("/step1", tutorH.ShowStep1)
			r.Post("/step1", tutorH.PostStep1Profile)

			r.Get("/step2", tutorH.ShowStep2Subjects)
			r.Post("/step2", tutorH.PostStep2Subjects)

			r.Get("/step3", tutorH.ShowStep3Qualifications)
			r.Post("/upload", tutorH.UploadQualification)
			r.Delete("/qualification/{id}", tutorH.DeleteQualification)

			r.Get("/step4", tutorH.ShowStep4Review)
			r.Post("/submit", tutorH.FinalizeApplication)

			r.Get("/cancel", tutorH.ShowConfirmCancel)
			r.Delete("/cancel", tutorH.CancelApplication)

			r.Get("/pending", tutorH.PendingReview)
		})

		r.Get("/", tutorH.Dashboard)
		r.Get("/center", tutorH.TutorCenter)
		r.Route("/availability", func(r chi.Router) {
			r.Get("/", tutoringH.ManageAvailability)
			r.Post("/", tutoringH.AddAvailability)
			r.Delete("/{id}", tutoringH.DeleteAvailability)
		})

		r.Route("/my-subjects", func(r chi.Router) {
			r.Get("/", tutorH.ManageSubjects)
			r.Post("/", tutorH.AddSubjectHub)
			r.Get("/new", tutorH.ShowAddSubjectModal)
			r.Get("/search", tutorH.SearchHubSubjects)
			r.Get("/{id}/delete-modal", tutorH.ConfirmDeleteHubSubject)
			r.Delete("/{id}", tutorH.DeleteSubjectHub)
		})

		r.Route("/sessions", func(r chi.Router) {
			r.Get("/", tutoringH.ShowSessions)
			r.Get("/cancel-modal", tutoringH.ShowCancelTutorBooking)
			r.Put("/{id}", tutoringH.CancelBooking)
			r.Get("/{id}/workspace", tutoringH.ShowBookingWorkspace)
			r.Post("/{id}/upload", tutoringH.UploadBookingFile)
			r.Get("/{id}/attachments/{file_id}/delete-modal", tutoringH.ShowBookingFileDeleteModal)
			r.Delete("/{id}/attachments/{file_id}", tutoringH.DeleteBookingFile)
			r.Get("/{id}/join", tutoringH.JoinSession)
		})

		r.Route("/classes", func(r chi.Router) {
			r.Get("/", tutoringH.ManageGroupClasses)
			r.Get("/new", tutoringH.ShowCreateClassModal)
			r.Post("/new", tutoringH.HandleCreateClass)
			r.Get("/{id}/publish", tutoringH.ShowPublishDraftModal)
			r.Post("/{id}/publish", tutoringH.HandlePublishDraft)
			r.Get("/{id}/delete-draft", tutoringH.ShowDeleteDraftModal)
			r.Delete("/{id}/draft", tutoringH.HandleDeleteDraft)
			r.Get("/{id}/delete", tutoringH.ShowSoftDeleteModal)
			r.Delete("/{id}", tutoringH.HandleSoftDeleteClass)
			r.Get("/{id}/roster", tutoringH.ShowClassDetailsPage)
			r.Get("/{id}/edit", tutoringH.ShowEditClassModal)
			r.Put("/{id}/edit", tutoringH.EditClass)
			r.Get("/{id}/end", tutoringH.ShowEndClassModal)
			r.Post("/{id}/end", tutoringH.HandleEndClass)
			r.Get("/{id}/sessions", tutoringH.ShowTutorClassSessions)
			r.Route("/sessions", func(r chi.Router) {
				r.Get("/{sessionID}/join", tutoringH.JoinGroupClassSession)
				r.Get("/{id}/workspace", tutoringH.ShowGroupSessionWorkspace)
				r.Post("/{id}/upload", tutoringH.UploadGroupClassFile)
				r.Get("/{id}/attachments/{file_id}/delete-modal", tutoringH.ShowGroupClassFileDeleteModal)
				r.Delete("/{id}/attachments/{file_id}", tutoringH.DeleteGroupClassFile)
			})
		})

		r.Route("/gigs", func(r chi.Router) {
			r.Get("/", assignH.TutorGigsHub)
			r.Get("/{id}", assignH.ViewDetails)
			r.Post("/{id}/claim/{student_id}", assignH.ClaimGig)
			r.Post("/{request_id}/upload", assignH.UploadSolution)
			r.Post("/{id}/request-payment", assignH.RequestPayment)
			r.Delete("/{id}/attachments/{file_id}", assignH.RemoveAttachment)
			r.Post("/{id}/terminate", assignH.TerminateAssignment)
			r.Get("/terminate-modal", assignH.ShowTerminateModal)
		})

		r.Route("/catalog", func(r chi.Router) {
			r.Get("/", marketplaceH.TutorCatalogHub)
			r.Get("/new", marketplaceH.ShowCreateProductPage)
			r.Post("/", marketplaceH.CreateProduct)

			r.Get("/{id}", marketplaceH.ManageProduct)
			r.Get("/{id}/delete-modal", marketplaceH.GetDeleteProductModal)
			r.Delete("/{id}", marketplaceH.DeleteProduct)

			r.Post("/{id}/submit", marketplaceH.SubmitProduct)
			r.Post("/{id}/upload", marketplaceH.UploadProductFile)
			r.Delete("/{id}/attachments/{file_id}", marketplaceH.DeleteProductFile)
		})

		r.Route("/library", func(r chi.Router) {
			r.Get("/", marketplaceH.UserLibraryHub)
			r.Get("/{id}", marketplaceH.ViewLibraryResource)
		})
	})

	r.Route("/users", func(r chi.Router) {
		r.Use(authMw.RequireAuth)

		r.Get("/profile", sH.ProfileSettings)
		r.Put("/profile", sH.UpdateUserProfile)

		r.Get("/change-password", sH.ShowChangePassword)
		r.Put("/password", sH.ChangePassword)

		r.Get("/set-password", sH.SetPasswordPage)
		r.Post("/set-password", sH.SetPassword)

		r.Get("/change-username", sH.ShowChangeUsername)
		r.Put("/username", sH.ChangeUsername)

		r.Get("/change-email", sH.ShowChangeEmailModal)
		r.Post("/change-email", sH.PostChangeEmail)

		r.Get("/delete-account", sH.ShowDeleteAccount)
		r.Put("/delete-account", sH.DeleteAccount)

		r.Get("/sessions/{token}/confirm-revoke", sH.ShowRevokeSessionModal)
		r.Delete("/sessions/{token}", sH.RevokeSession)
	})

	r.Route("/marketplace", func(r chi.Router) {
		r.Use(authMw.RequireAuth)

		r.Get("/", marketplaceH.ShowLanding)

		r.Route("/tutors", func(r chi.Router) {
			r.Get("/", tutoringH.FindTutors)
			r.Get("/{id}", tutoringH.ShowTutorProfile)
		})

		r.Route("/classes", func(r chi.Router) {
			r.Get("/", tutoringH.FindGroupClasses)
			r.Get("/{id}", tutoringH.GetClassDetails)
		})

		r.Get("/products", marketplaceH.FindProducts)
		r.Get("/products/{id}", marketplaceH.GetProductDetail)

		r.Group(func(r chi.Router) {
			r.Use(authMw.RequireRoles("student", "tutor"))

			r.Post("/products/{id}/purchase", marketplaceH.ProcessPurchase)

			r.Post("/products/{id}/bookmark", marketplaceH.ProcessBookmark)
			r.Delete("/products/{id}/bookmark", marketplaceH.RemoveBookmarkByProduct)

			r.Get("/purchases/{id}/delete-modal", marketplaceH.GetRemoveBookmarkModal)
			r.Delete("/purchases/{id}", marketplaceH.RemoveBookmarkByPurchase)
		})

		r.Route("/gigs", func(r chi.Router) {
			r.Get("/", assignH.FindMarketplaceGigs)
			r.Get("/{id}/modal", assignH.ShowClaimModal)
			r.Get("/{id}/confirm-modal", assignH.ShowClaimConfirmationModal)
		})
	})

	// Media files
	r.Route("/media", func(r chi.Router) {
		r.Use(authMw.RequireAuth)

		r.Get("/view/{id}", mediaH.Download)
	})

	r.Route("/wallet", func(r chi.Router) {
		r.Use(authMw.RequireAuth)

		r.Get("/", walletH.WalletDashboard)
		r.Get("/payout-modal", walletH.ShowPayoutModal)
		r.Post("/withdraw", walletH.ProcessWithdrawal)
		r.Get("/ledger/{id}/{created_at}", walletH.LedgerDetail)
	})

	r.Route("/payments", func(r chi.Router) {
		r.Use(authMw.RequireAuth)
		r.Get("/modal/{invoiceID}/{created_at}", payH.GetModal)
		r.Post("/{invoiceID}", payH.ProcessPayment)
		r.Get("/status/{chargeID}", payH.CheckPaymentStatus)
	})

	r.Route("/disputes", func(r chi.Router) {
		r.Use(authMw.RequireAuth)

		r.Get("/modal", dispH.GetDisputeModal)
		r.Post("/submit", dispH.PostDispute)
	})

	r.Route("/reviews", func(r chi.Router) {
		r.Use(authMw.RequireAuth)

		r.Get("/modal", revH.GetReviewModal)
		r.Post("/submit", revH.PostReview)
	})

	r.Route("/notifications", func(r chi.Router) {
		r.Use(authMw.RequireAuth)

		r.Get("/", nH.NotificationPage)
		r.Get("/{id}/view", nH.ViewNotification)
		r.Get("/{id}", nH.GetNotification)

		r.Post("/bulk-mark-read", nH.BulkUpdateNotifications)
		r.Post("/bulk-mark-unread", nH.BulkUpdateNotifications)
		r.Put("/bulk-delete", nH.BulkUpdateNotifications)
	})

	r.Route("/chat", func(r chi.Router) {
		r.Use(authMw.RequireAuth)
		r.Get("/", chatH.ListRooms)
		r.Post("/room/{id}/pin", chatH.TogglePin)
		r.Get("/support", chatH.StartSupportChat)
		r.Get("/direct/{id}", chatH.StartDirectChat)
		r.Get("/room/{id}", chatH.ShowRoom)
		r.Get("/room/{id}/clear", chatH.ConfirmClearChat)
		r.Delete("/room/{id}/clear", chatH.HandleClearChat)
	})

	r.Group(func(r chi.Router) {
		r.Use(authMw.RequireAuth)
		r.Get("/ws/notifications", nH.HandleWS)
		r.Get("/ws/chat/{id}", chatH.HandleWS)
	})

	r.Route("/meet", func(r chi.Router) {
		r.Use(authMw.RequireAuth)
		r.Get("/{roomID}/{memberCount}", meetH.JoinMeeting)
		r.Post("/{roomID}/mute/{participantID}", meetH.PostMute)
		r.Post("/{roomID}/remove/{participantID}", meetH.PostRemove)
		r.Post("/{roomID}/end", meetH.PostEnd)
	})

	r.Post("/webhooks/livekit", meetH.HandleWebhook)

	return r
}
