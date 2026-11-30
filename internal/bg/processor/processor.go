// Package processor handlers events created by cron jobs and workers
package processor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"strings"
	"time"

	"qlikrasen/internal/bg/jobs"
	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/db"
	"qlikrasen/internal/media"
	"qlikrasen/internal/messaging/notifications"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/finutils"
	"qlikrasen/internal/pkg/mailer"
	"qlikrasen/internal/pkg/monitor"
	"qlikrasen/internal/pkg/paychangu"
	"qlikrasen/internal/pkg/safego"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"
	"qlikrasen/internal/pkg/sysconfig"

	"github.com/Rhymond/go-money"
	"github.com/google/uuid"
	"github.com/i-christian/pgqueue"
	"github.com/sqlc-dev/pqtype"
)

// Processor defines an interface for running tasks
type Processor interface {
	Start() error
	Shutdown()
}

type TaskProcessor struct {
	logger      *slog.Logger
	db          *sql.DB
	queries     *database.Queries
	distributor *worker.TaskDistributor
	server      *pgqueue.Server
	paychangu   *paychangu.PayChangu
	hub         *notifications.Hub
	sysConfig   *sysconfig.Cache
	connStr     string
	concurrency uint8
	mailer      *mailer.Mailer
	media       *media.MediaService
	appMonitor  *monitor.AppMonitor
}

func NewTaskProcessor(logger *slog.Logger, db *sql.DB, connStr string, distributor *worker.TaskDistributor, concurrency uint8, q *database.Queries, sysConfig *sysconfig.Cache, pay *paychangu.PayChangu, mailer *mailer.Mailer, media *media.MediaService, hub *notifications.Hub, appMonitor *monitor.AppMonitor) *TaskProcessor {
	return &TaskProcessor{
		logger:      logger,
		db:          db,
		queries:     q,
		distributor: distributor,
		connStr:     connStr,
		concurrency: concurrency,
		paychangu:   pay,
		mailer:      mailer,
		sysConfig:   sysConfig,
		media:       media,
		hub:         hub,
		appMonitor:  appMonitor,
	}
}

// Start starts a task processor/consumer in a gourotine
func (p *TaskProcessor) Start() error {
	mux := pgqueue.NewServeMux()

	mux.HandleFunc(worker.TaskSendEmail, p.ProcessTaskSendEmail)
	mux.HandleFunc(worker.TaskLogAudit, p.ProcessLogAudit)
	mux.HandleFunc(worker.TaskSystemHealthCheck, p.ProcessSystemHealthCheck)
	mux.HandleFunc(worker.TaskDailyMaintenance, p.ProcessDailyMaintenance)
	mux.HandleFunc(worker.TaskGenerateInvoices, p.ProcessGenerateInvoices)
	mux.HandleFunc(worker.TaskProcessPayment, p.ProcessPayment)
	mux.HandleFunc(worker.TaskCreateNotification, p.ProcessCreateNotification)
	mux.HandleFunc(worker.TaskVerifyPayments, p.ProcessVerifyStalePayments)
	mux.HandleFunc(worker.TaskVerifyPayouts, p.ProcessVerifyStalePayouts)
	mux.HandleFunc(worker.TaskReleaseEscrow, p.ProcessReleaseEscrow)
	mux.HandleFunc(worker.TaskBookingReminder, p.ProcessBookingReminders)
	mux.HandleFunc(worker.TaskExpireAssignments, p.ProcessExpireAssignments)
	mux.HandleFunc(worker.TaskCancelMissedBookings, p.ProcessCancelMissedBookings)
	mux.HandleFunc(worker.TaskMaterializeNewClass, p.ProcessMaterializeNewClass)
	mux.HandleFunc(worker.TaskGroupClassAutoClose, p.ProcessGroupClassAutoClose)
	mux.HandleFunc(worker.TaskMaterializeClasses, p.ProcessMaterializeClasses)
	mux.HandleFunc(worker.TaskMonthlyClassBilling, p.ProcessMonthlyClassBilling)
	mux.HandleFunc(worker.TaskProcessAutoPayment, p.ProcessAutoPayment)
	mux.HandleFunc(worker.TaskEnrollmentCleanup, p.ProcessEnrollmentCleanup)
	mux.HandleFunc(worker.TaskAssignmentReminder, p.ProcessAssignmentReminders)

	svr := pgqueue.NewServer(p.db, p.connStr, int(p.concurrency), mux, pgqueue.WithBatchSize(10))
	if err := svr.Start(); err != nil {
		return err
	}

	p.server = svr
	return nil
}

func (p *TaskProcessor) Shutdown(ctx context.Context) {
	if err := p.server.Shutdown(ctx); err != nil {
		log.Printf("Shutdown error: %v\n", err)
	}
}

func (p *TaskProcessor) ProcessTaskSendEmail(ctx context.Context, task *pgqueue.Task) error {
	var payload worker.EmailPayload
	if err := json.Unmarshal(task.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal payload: %w", err)
	}

	err := p.mailer.Send(payload.Recipient, payload.TemplateFile, payload.Data)
	if err != nil {
		errutil.LogError(p.logger, errutil.LogDetails{
			Message: "failed to send email",
			Details: map[string]string{
				"recipient": payload.Recipient,
				"error":     err.Error(),
			},
		})
		return err
	}

	return nil
}

func (p *TaskProcessor) ProcessDailyMaintenance(ctx context.Context, task *pgqueue.Task) error {
	pCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tables := db.PartionedTables()

	for idx := range tables {
		if err := p.queries.ManageMonthlyPartition(ctx, tables[idx]); err != nil {
			errutil.LogError(p.logger, errutil.LogDetails{
				Message: "failed to create next month partition",
				Details: map[string]string{"table": tables[idx], "error": err.Error()},
			})
			continue
		}
	}

	expiredCounts, err := jobs.CleanUpExpired(pCtx, p.db)
	if err != nil {
		return fmt.Errorf("failed to cleanup tokens %w", err)
	}

	expiredMedia, err := p.queries.SoftDeleteExpiredMedia(ctx, 180)
	if err != nil {
		p.logger.Error("failed to sweep expired media", "error", err)
	}

	purgedCount, err := p.media.PurgeDeletedFiles(pCtx, 100)
	if err != nil {
		p.logger.Error("media purge failed", "error", err)
		return err
	}

	p.logger.Info(
		"system cleanup completed",
		"notifications_partitions_dropped", expiredCounts.NotificationsDeleted,
		"action_tokens_deleted", expiredCounts.ActionTokensDeleted,
		"audit_logs_partitions_dropped", expiredCounts.AuditLogsDeleted, "tracking_transactions", expiredCounts.PaymentTracksDeleted, "expired_media_soft_deleted", len(expiredMedia), "media_files_purged", purgedCount, "escrow_holds_deleted", expiredCounts.EscrowHoldsDeleted, "rooms_deleted", expiredCounts.RoomsDeleted, "tickets_partitions_dropped", expiredCounts.TicketsDeleted, "messages_purged", expiredCounts.MessagesPurged,
	)
	return nil
}

func (p *TaskProcessor) ProcessSystemHealthCheck(ctx context.Context, task *pgqueue.Task) error {
	if p.appMonitor == nil {
		errutil.LogWarn(p.logger, errutil.LogDetails{
			Message: "health check failed",
			Details: map[string]string{
				"warning": "health check task bypassed: appMonitor not injected into processor",
			},
		})

		return nil
	}

	if err := p.appMonitor.RunHealthSweep(ctx); err != nil {
		errutil.LogError(p.logger, errutil.LogDetails{
			Message: "system health sweep failed",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		return err
	}

	return nil
}

func (p *TaskProcessor) ProcessLogAudit(ctx context.Context, task *pgqueue.Task) error {
	if p.queries == nil {
		return fmt.Errorf("database queries not initialized")
	}

	var payload worker.AuditPayload
	if err := json.Unmarshal(task.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal payload: %w", err)
	}

	params := database.CreateAuditLogParams{
		ActorID:    uuid.NullUUID{UUID: payload.ActorID, Valid: true},
		ActionType: payload.ActionType,
		TargetID:   payload.TargetID,
		Details:    pqtype.NullRawMessage{RawMessage: payload.Details, Valid: true},
		IpAddress:  sql.NullString{String: payload.IPAddress, Valid: true},
	}

	_, err := p.queries.CreateAuditLog(ctx, params)
	if err != nil {
		return err
	}

	return nil
}

func (p *TaskProcessor) ProcessCreateNotification(ctx context.Context, task *pgqueue.Task) error {
	if p.queries == nil {
		return fmt.Errorf("database queries not initialized")
	}

	var payload worker.NotificationPayload
	if err := json.Unmarshal(task.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal notification payload: %w", err)
	}

	if len(payload.UserIDs) == 0 {
		return nil
	}

	notificationIDs := make([]uuid.UUID, len(payload.UserIDs))
	createdAts := make([]time.Time, len(payload.UserIDs))

	for i := range payload.UserIDs {
		id, t, err := stringutil.NewUUIDv7()
		if err != nil {
			return fmt.Errorf("failed to create notificationID: %w", err)
		}
		notificationIDs[i] = id
		createdAts[i] = t
	}

	params := database.CreateNewNotificationParams{
		NotificationIds: notificationIDs,
		UserIds:         payload.UserIDs,
		CreatedAts:      createdAts,
		Type:            payload.Type,
		Message:         payload.Message,
		Link:            sql.NullString{String: payload.Link, Valid: payload.Link != ""},
	}

	if err := p.queries.CreateNewNotification(ctx, params); err != nil {
		return fmt.Errorf("failed to create notification: %w", err)
	}

	for idx := range payload.UserIDs {
		safego.Run(p.logger, func() {
			p.hub.BroadcastUpdate(context.Background(), payload.UserIDs[idx])
		})
	}

	return nil
}

func (p *TaskProcessor) ProcessGenerateInvoices(ctx context.Context, task *pgqueue.Task) error {
	var payload worker.InvoiceGenerationPayload
	if err := json.Unmarshal(task.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal payload: %w", err)
	}

	if payload.Amount == "0" || payload.Amount == "0.00" || payload.Amount == "" {
		errutil.LogInfo(p.logger, errutil.LogDetails{
			Message: "skipping invoice generation for zero amount",
			Details: map[string]string{
				"source_type": string(payload.SourceType),
				"source_id":   payload.SourceID.String(),
				"amount":      payload.Amount,
				"desc":        payload.Description,
			},
		})
		return nil
	}

	metadata := map[string]string{
		"beneficiary_id": payload.BeneficiaryID.UUID.String(),
	}
	metaJSON, err := json.Marshal(metadata)
	if err != nil {
		return fmt.Errorf("failed to marshal metadata: %w", err)
	}

	prefix := strings.ToUpper(string(payload.SourceType)[:3])
	randomText, _ := securityutils.GenerateStringAndHash()
	invNo := fmt.Sprintf("%s-%s-%s", prefix, time.Now().Format("2006"), randomText[:8])

	params := database.CreateNewInvoiceParams{
		UserID:        payload.UserID,
		SourceType:    payload.SourceType,
		SourceID:      payload.SourceID,
		InvoiceNumber: invNo,
		Description:   payload.Description,
		TotalAmount:   payload.Amount,
		Currency:      money.MWK,
		DueDate:       payload.DueDate,
		Metadata:      metaJSON,
	}

	newInvoice, isNew, err := finutils.SafelyCreateInvoice(ctx, p.db, p.queries, params)
	if err != nil {
		return fmt.Errorf("failed to create invoice: %w", err)
	}

	if !isNew {
		return nil
	}

	msg := fmt.Sprintf("You have been issued an invoice %s for %s. Please complete payment by %s.", newInvoice.InvoiceNumber, payload.Description, newInvoice.DueDate.Format("Jan 02, 2006"))

	notifications.Notify(p.distributor, []uuid.UUID{payload.UserID}, database.MessagingNotificationTypeNewInvoice, msg, p.logger, "/wallet")

	return nil
}

func (p *TaskProcessor) ProcessPayment(ctx context.Context, task *pgqueue.Task) error {
	var payload worker.WebHookPaymentPayload
	if err := json.Unmarshal(task.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal payload: %w", err)
	}

	if !strings.Contains(payload.EventType, "charge") {
		errutil.LogError(p.logger, errutil.LogDetails{
			Message: "wrong webhook event",
			Details: map[string]string{
				"expected_eventType": "charge",
				"got":                payload.EventType,
			},
		})
		return errors.New("wrong webhook event")
	}

	exists, err := p.queries.CheckPaymentExists(ctx, database.CheckPaymentExistsParams{
		ProviderRef:   sql.NullString{String: payload.ChargeID, Valid: true},
		CreatedBefore: int32(90),
	})
	if err != nil {
		return err
	}
	if exists {
		errutil.LogError(
			p.logger,
			errutil.LogDetails{
				Message: "payment already processed",
				Details: map[string]string{
					"charge_id": payload.ChargeID,
				},
			},
		)
		return nil
	}

	pCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	isValid, realAmount, _, err := p.paychangu.VerifyTransactionOnGateway(pCtx, payload.ChargeID, payload.PaymentMethod)
	if err != nil {
		return fmt.Errorf("verification api failed: %w", err)
	}

	if !isValid {
		errutil.LogWarn(
			p.logger,
			errutil.LogDetails{
				Message: "fraud detection: webhook said success but api said failed",
				Details: map[string]string{
					"charge_id": payload.ChargeID,
				},
			},
		)
		return nil
	}

	currencyToRecord := payload.Currency
	if currencyToRecord == "" {
		currencyToRecord = money.MWK
	}

	updatedInv, err := finutils.RecordOnlinePayment(
		p.db,
		p.queries,
		realAmount,
		currencyToRecord,
		payload.InvoiceID,
		payload.InvoiceCreatedAt,
		payload.ChargeID,
		payload.PaymentMethod,
		p.sysConfig,
		p.logger,
	)
	if err != nil {
		return err
	}

	if updatedInv.Status == database.PaymentsInvoiceStatusPaid {
		if err := finutils.FinalizeFulfillment(ctx, p.queries, updatedInv); err != nil {
			errutil.LogError(p.logger, errutil.LogDetails{
				Message: "Payment succeeded but fulfillment failed",
				Details: map[string]string{"invoice_id": payload.InvoiceID.String(), "error": err.Error()},
			})
		}
	}

	finutils.SendSuccessNotification(p.distributor, p.queries, updatedInv.UserID, int64(realAmount), updatedInv.Status, payload.ChargeID, p.logger)

	return nil
}

func (p *TaskProcessor) ProcessVerifyStalePayments(ctx context.Context, task *pgqueue.Task) error {
	staleTracks, err := p.queries.ListStalePaymentTracks(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch stale tracks: %w", err)
	}

	for idx := range staleTracks {
		if err := p.recoverTrack(ctx, staleTracks[idx]); err != nil {
			errutil.LogError(p.logger, errutil.LogDetails{
				Message: "failed to process stale track",
				Details: map[string]string{"charge_id": staleTracks[idx].ChargeID, "error": err.Error()},
			})
			continue
		}
	}
	return nil
}

func (p *TaskProcessor) recoverTrack(ctx context.Context, track database.PaymentsTrackPayment) error {
	pCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	isSuccess, amount, currency, err := p.paychangu.VerifyTransactionOnGateway(pCtx, track.ChargeID, track.PaymentProvider.PaymentsPaymentProvider)
	if err != nil {
		return p.handleGatewayError(ctx, track, err)
	}

	if isSuccess {
		return p.finalizeRecoveredPayment(ctx, track, amount, currency)
	}

	return p.queries.SoftDeletePaymentChargeTracking(ctx, database.SoftDeletePaymentChargeTrackingParams{
		ChargeID:  track.ChargeID,
		ExpiresAt: sql.NullTime{Time: time.Now(), Valid: true},
	})
}

func (p *TaskProcessor) handleGatewayError(ctx context.Context, track database.PaymentsTrackPayment, err error) error {
	errMsg := err.Error()

	if strings.Contains(errMsg, "INSUFFICIENT_FUNDS") || strings.Contains(errMsg, "DECLINED") || strings.Contains(errMsg, "404") || strings.Contains(errMsg, "not found") {

		errutil.LogWarn(p.logger, errutil.LogDetails{
			Message: "payment declined or not found, dropping track",
			Details: map[string]string{
				"charge_id": track.ChargeID,
				"reason":    errMsg,
			},
		})

		if strings.Contains(errMsg, "INSUFFICIENT_FUNDS") || strings.Contains(errMsg, "DECLINED") {
			if invDetails, err := p.queries.GetInvoiceDetails(ctx, database.GetInvoiceDetailsParams{InvoiceID: track.InvoiceID, CreatedAt: track.InvoiceCreatedAt}); err == nil {
				msg := fmt.Sprintf("Your payment attempt (%s) failed: %s", track.ChargeID, errMsg)

				notifications.Notify(p.distributor, []uuid.UUID{invDetails.UserID}, database.MessagingNotificationTypePaymentReceived, msg, p.logger, "")
			}
		}

		return p.queries.SoftDeletePaymentChargeTracking(ctx, database.SoftDeletePaymentChargeTrackingParams{
			ExpiresAt: sql.NullTime{Time: time.Now(), Valid: true},
			ChargeID:  track.ChargeID,
		})
	}

	return err
}

func (p *TaskProcessor) finalizeRecoveredPayment(ctx context.Context, track database.PaymentsTrackPayment, amount int, currency string) error {
	dbCurrency := stringutil.NormaliseCurrency(currency)

	inv, err := finutils.RecordOnlinePayment(
		p.db,
		p.queries,
		amount,
		dbCurrency,
		track.InvoiceID,
		track.InvoiceCreatedAt,
		track.ChargeID,
		track.PaymentProvider.PaymentsPaymentProvider,
		p.sysConfig,
		p.logger,
	)
	if err != nil {
		return err
	}

	if inv.Status == database.PaymentsInvoiceStatusPaid {
		if err := finutils.FinalizeFulfillment(ctx, p.queries, inv); err != nil {
			errutil.LogError(p.logger, errutil.LogDetails{
				Message: "Recovered payment succeeded but fulfillment failed",
				Details: map[string]string{"invoice_id": inv.InvoiceID.String(), "error": err.Error()},
			})
		}
	}

	finutils.SendSuccessNotification(p.distributor, p.queries, inv.UserID, int64(amount), inv.Status, track.ChargeID, p.logger)
	return nil
}

func (p *TaskProcessor) ProcessVerifyStalePayouts(ctx context.Context, task *pgqueue.Task) error {
	pCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stalePayouts, err := p.queries.ListStaleWithdrawals(ctx, 30)
	if err != nil {
		return fmt.Errorf("failed to fetch stale payouts: %w", err)
	}

	for idx := range stalePayouts {
		var status string
		reason := "payout_rejected"
		var apiErr error

		switch stalePayouts[idx].DestinationProvider {
		case database.WalletPayoutProviderMobileMoney:
			resp, err := p.paychangu.GetMobileMoneyPayoutDetails(pCtx, stalePayouts[idx].ProviderRef.String)
			if err == nil {
				status = resp.Data.Status
			}
			apiErr = err
		case database.WalletPayoutProviderBankTransfer:
			resp, err := p.paychangu.GetBankPayoutDetails(pCtx, stalePayouts[idx].ProviderRef.String)
			if err == nil {
				status = resp.Data.Status
			}
			apiErr = err
		}

		if apiErr != nil {
			reason = apiErr.Error()
		} else if status == "" {
			reason = "gateway_returned_empty_status"
		}

		if apiErr != nil {
			errutil.LogWarn(p.logger, errutil.LogDetails{
				Message: "could not verify payout status, will retry later",
				Details: map[string]string{
					"charge_id": stalePayouts[idx].ProviderRef.String,
				},
			})
			continue
		}

		switch strings.ToLower(status) {
		case "success", "successful", "completed":
			_, err = p.queries.UpdateWithdrawalStatus(ctx, database.UpdateWithdrawalStatusParams{
				ProviderRef: stalePayouts[idx].ProviderRef,
				Status:      database.WalletWithdrawalStatusCompleted,
			})
			if err == nil {
				finutils.SendPayoutSuccessNotification(p.distributor, stalePayouts[idx].UserID, stalePayouts[idx].Amount, stalePayouts[idx].ProviderRef.String, p.logger)
			}
		case "failed", "reversed", "declined":
			err := finutils.RefundFailedWithdrawal(ctx, p.db, p.queries, stalePayouts[idx].UserID, stalePayouts[idx].ProviderRef.String, stalePayouts[idx].Amount, "gateway verification: "+reason)
			if err != nil {
				errutil.LogError(p.logger, errutil.LogDetails{
					Message: "critical: failed to refund user for failed payout",
					Details: map[string]string{
						"charge_id": stalePayouts[idx].ProviderRef.String,
						"error":     err.Error(),
					},
				})
			} else {
				finutils.SendPayoutFailureNotification(p.distributor, stalePayouts[idx].UserID, stalePayouts[idx].Amount, stalePayouts[idx].ProviderRef.String, p.logger)
			}
		}
	}
	return nil
}

func (p *TaskProcessor) ProcessReleaseEscrow(ctx context.Context, task *pgqueue.Task) error {
	releasedCount, err := p.queries.ReleaseDueEscrows(ctx)
	if err != nil {
		errutil.LogError(p.logger, errutil.LogDetails{
			Message: "failed to release escrows",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		return err
	}

	errutil.LogInfo(p.logger, errutil.LogDetails{
		Message: "escrow release complete",
		Details: map[string]string{
			"holds_released": fmt.Sprint(releasedCount),
		},
	})

	return nil
}

func (p *TaskProcessor) ProcessBookingReminders(ctx context.Context, task *pgqueue.Task) error {
	upcoming, err := p.queries.ListUpcomingBookingsForDailyReminder(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch tomorrow's bookings: %w", err)
	}

	var processedIDs []uuid.UUID

	for idx := range upcoming {
		msg := fmt.Sprintf("Reminder: You have a tutoring session tomorrow at %s.",
			upcoming[idx].ScheduledAt.Format("15:04"))

		notifications.Notify(p.distributor, []uuid.UUID{upcoming[idx].StudentID, upcoming[idx].TutorID}, database.MessagingNotificationTypeBookingReminder, msg, p.logger, "")

		processedIDs = append(processedIDs, upcoming[idx].BookingID)
	}

	err = p.queries.MarkReminderAsSent(ctx, processedIDs)
	if err != nil {
		return err
	}

	errutil.LogInfo(p.logger, errutil.LogDetails{
		Message: "booking notification reminders scheduled",
		Details: map[string]string{
			"count": fmt.Sprint(len(upcoming)),
		},
	})

	return nil
}

func (p *TaskProcessor) ProcessExpireAssignments(ctx context.Context, task *pgqueue.Task) error {
	p.logger.Info("starting assignment expiry scan")

	err := p.queries.ExpireStaleRequests(ctx)
	if err != nil {
		errutil.LogError(p.logger, errutil.LogDetails{
			Message: "failed to expire stale assignments",
			Details: map[string]string{"error": err.Error()},
		})
		return err
	}

	return nil
}

// ProcessCancelMissedBookings automatically cancels past-due pending bookings and refunds the student.
func (p *TaskProcessor) ProcessCancelMissedBookings(ctx context.Context, task *pgqueue.Task) error {
	missedBookings, err := p.queries.GetMissedBookings(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch missed bookings: %w", err)
	}

	successCount := 0
	for idx := range missedBookings {
		err := finutils.CancelAndRefundBooking(ctx, p.db, p.queries, missedBookings[idx].BookingID, missedBookings[idx].StudentID, p.logger)
		if err != nil {
			errutil.LogError(p.logger, errutil.LogDetails{
				Message: "failed to auto-cancel missed booking",
				Details: map[string]string{
					"booking_id": missedBookings[idx].BookingID.String(),
					"error":      err.Error(),
				},
			})
			continue
		}

		successCount++

		notifications.Notify(
			p.distributor,
			[]uuid.UUID{missedBookings[idx].StudentID, missedBookings[idx].TutorID},
			database.MessagingNotificationTypeGeneric,
			fmt.Sprintf("Booking Cancelled: The session scheduled for %s was auto-cancelled because it was not completed.", missedBookings[idx].ScheduledAt.Format("Jan 02 at 15:04")),
			p.logger,
			"",
		)
	}

	completedGroupSessions, err := p.queries.CompleteMissedGroupSessions(ctx)
	if err != nil {
		errutil.LogError(p.logger, errutil.LogDetails{
			Message: "failed to complete missed group class sessions",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
	}

	errutil.LogInfo(p.logger, errutil.LogDetails{
		Message: "missed bookings and sessions sweep complete",
		Details: map[string]string{
			"refunded_1on1_count":      fmt.Sprint(successCount),
			"completed_group_sessions": fmt.Sprint(len(completedGroupSessions)),
		},
	})

	return nil
}

// ProcessMaterializeNewClass handles the immediate generation of a 4-week session window for a newly created class.
func (p *TaskProcessor) ProcessMaterializeNewClass(ctx context.Context, task *pgqueue.Task) error {
	var payload worker.MaterializeNewClassPayload
	if err := json.Unmarshal(task.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal payload: %w", err)
	}

	schedules, err := p.queries.GetSchedulesByClassID(ctx, payload.ClassID)
	if err != nil {
		return fmt.Errorf("failed to fetch class schedules: %w", err)
	}

	now := time.Now()
	windowEnd := now.AddDate(0, 0, 28)
	sessionsCreated := 0

	for idx := range schedules {
		loc, err := time.LoadLocation(schedules[idx].Timezone)
		if err != nil {
			loc, _ = time.LoadLocation("Africa/Blantyre")
		}

		nowLocal := time.Now().In(loc)
		startBase := nowLocal
		if schedules[idx].StartDate.After(nowLocal) {
			startBase = schedules[idx].StartDate.In(loc)
		}

		daysUntilNext := (int(schedules[idx].DayOfWeek) - int(startBase.Weekday()) + 7) % 7

		if daysUntilNext == 0 && startBase.YearDay() == nowLocal.YearDay() {
			classTimeToday := time.Date(
				nowLocal.Year(), nowLocal.Month(), nowLocal.Day(),
				schedules[idx].StartTime.Hour(), schedules[idx].StartTime.Minute(),
				0, 0, loc,
			)
			if nowLocal.After(classTimeToday) {
				daysUntilNext = 7
			}
		}

		nextDate := startBase.AddDate(0, 0, daysUntilNext)

		for d := nextDate; d.Before(windowEnd.In(loc)); d = d.AddDate(0, 0, 7) {
			if schedules[idx].EndDate.Valid {
				endOfDay := schedules[idx].EndDate.Time.Add(24 * time.Hour).Add(-time.Nanosecond)
				if d.After(endOfDay) {
					break
				}
			}

			scheduledAt := time.Date(
				d.Year(), d.Month(), d.Day(),
				schedules[idx].StartTime.Hour(), schedules[idx].StartTime.Minute(),
				0, 0, loc,
			)

			_, err := p.queries.CreateClassSession(ctx, database.CreateClassSessionParams{
				ClassID:         payload.ClassID,
				ScheduledAt:     scheduledAt,
				DurationMinutes: schedules[idx].DurationMinutes,
			})
			if err != nil {
				if !errutil.IsPlpgExceptionError(err) {
					errutil.LogError(p.logger, errutil.LogDetails{
						Message: "failed to materialize new class session",
						Details: map[string]string{
							"class_id": payload.ClassID.String(),
							"date":     scheduledAt.Format(time.DateTime),
							"error":    err.Error(),
						},
					})
				}
				continue
			}

			sessionsCreated++
			if schedules[idx].ClassType == database.TutoringClassTypeWorkshop {
				break
			}

		}
	}

	errutil.LogInfo(p.logger, errutil.LogDetails{
		Message: "immediate class materialization complete",
		Details: map[string]string{
			"class_id":         payload.ClassID.String(),
			"sessions_created": fmt.Sprint(sessionsCreated),
		},
	})

	return nil
}

// ProcessGroupClassAutoClose marks group class as complete to prevent future enrollment
func (p *TaskProcessor) ProcessGroupClassAutoClose(ctx context.Context, task *pgqueue.Task) error {
	classIDs, err := p.queries.AutoCloseCompletedClasses(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("failed to auto-close classes: %w", err)
	}

	if len(classIDs) > 0 {
		errutil.LogInfo(p.logger, errutil.LogDetails{
			Message: "auto completed classes",
			Details: map[string]string{
				"affected_classes_count": fmt.Sprintf("%d", len(classIDs)),
			},
		})
	}

	return nil
}

// ProcessMaterializeClasses runs nightly to generate instances of recurring class schedules
// on a rolling 4-week (28 day) window.
func (p *TaskProcessor) ProcessMaterializeClasses(ctx context.Context, task *pgqueue.Task) error {
	schedules, err := p.queries.GetActiveSchedulesForMaterialization(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch active schedules: %w", err)
	}

	now := time.Now()
	windowEnd := now.AddDate(0, 0, 28)
	sessionsCreated := 0

	for idx := range schedules {
		loc, err := time.LoadLocation(schedules[idx].Timezone)
		if err != nil {
			loc, _ = time.LoadLocation("Africa/Blantyre")
		}

		nowLocal := time.Now().In(loc)
		startBase := nowLocal
		if schedules[idx].StartDate.After(nowLocal) {
			startBase = schedules[idx].StartDate.In(loc)
		}

		daysUntilNext := (int(schedules[idx].DayOfWeek) - int(startBase.Weekday()) + 7) % 7

		if daysUntilNext == 0 && startBase.YearDay() == nowLocal.YearDay() {
			classTimeToday := time.Date(
				nowLocal.Year(), nowLocal.Month(), nowLocal.Day(),
				schedules[idx].StartTime.Hour(), schedules[idx].StartTime.Minute(),
				0, 0, loc,
			)
			if nowLocal.After(classTimeToday) {
				daysUntilNext = 7
			}
		}

		nextDate := startBase.AddDate(0, 0, daysUntilNext)

		for d := nextDate; d.Before(windowEnd.In(loc)); d = d.AddDate(0, 0, 7) {
			if schedules[idx].EndDate.Valid {
				endOfDay := schedules[idx].EndDate.Time.Add(24 * time.Hour).Add(-time.Nanosecond)
				if d.After(endOfDay) {
					break
				}
			}

			scheduledAt := time.Date(
				d.Year(), d.Month(), d.Day(),
				schedules[idx].StartTime.Hour(), schedules[idx].StartTime.Minute(),
				0, 0, loc,
			)

			_, err := p.queries.CreateClassSession(ctx, database.CreateClassSessionParams{
				ClassID:         schedules[idx].ClassID,
				ScheduledAt:     scheduledAt,
				DurationMinutes: schedules[idx].DurationMinutes,
			})
			if err != nil {
				if !errutil.IsPlpgExceptionError(err) && !errutil.IsUniqueViolation(err) && !errutil.IsExclusionViolation(err) {
					errutil.LogError(p.logger, errutil.LogDetails{
						Message: "failed to materialise session",
						Details: map[string]string{
							"class_id": schedules[idx].ClassID.String(),
							"date":     scheduledAt.Format(time.DateTime),
							"error":    err.Error(),
						},
					})
				}
				continue
			}
			sessionsCreated++

			if schedules[idx].ClassType == database.TutoringClassTypeWorkshop {
				break
			}
		}
	}

	errutil.LogInfo(p.logger, errutil.LogDetails{
		Message: "group class materialization complete",
		Details: map[string]string{
			"schedules_processed": fmt.Sprint(len(schedules)),
			"sessions_created":    fmt.Sprint(sessionsCreated),
		},
	})

	return nil
}

// ProcessMonthlyClassBilling sweeps for unpaid overdue enrollments to suspend them,
// releases locked funds for completed cycles, and generates new invoices for active students.
func (p *TaskProcessor) ProcessMonthlyClassBilling(ctx context.Context, task *pgqueue.Task) error {
	suspendedIDs, err := p.queries.SuspendOverdueEnrollments(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		errutil.LogError(p.logger, errutil.LogDetails{
			Message: "failed to suspend overdue student enrollment",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
	}

	renewingEnrollments, err := p.queries.PopEnrollmentsForRenewal(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch renewing enrollments: %w", err)
	}

	invoicesGenerated := 0
	for idx := range renewingEnrollments {
		if err := p.queries.ResolveMonthlyClassSuccess(ctx, renewingEnrollments[idx].EnrollmentID); err != nil {
			if !errutil.IsNoInvoiceFound(err) {
				errutil.LogError(p.logger, errutil.LogDetails{
					Message: "monthly class resolution failure",
					Details: map[string]string{
						"error": err.Error(),
						"id":    renewingEnrollments[idx].EnrollmentID.String(),
					},
				})
			}
		}

		mStudBalance := stringutil.ToMoney(renewingEnrollments[idx].StudentBalance, money.MWK)
		mPrice := stringutil.ToMoney(renewingEnrollments[idx].Price, money.MWK)
		diff, _ := mStudBalance.GreaterThanOrEqual(mPrice)
		if renewingEnrollments[idx].AutoRenew && diff {
			p.distributor.DistributeClassAutoPayment(ctx, &worker.AutoPayInvoicePayload{
				StudentID:    renewingEnrollments[idx].StudentID,
				TutorID:      renewingEnrollments[idx].TutorID,
				EnrollmentID: renewingEnrollments[idx].EnrollmentID,
				Amount:       renewingEnrollments[idx].Price,
				Description:  fmt.Sprintf("Auto-renewal: %s", renewingEnrollments[idx].Title),
			})

			continue
		}

		dueDate := time.Now().AddDate(0, 0, 7)
		invoicePayload := worker.InvoiceGenerationPayload{
			UserID:        renewingEnrollments[idx].StudentID,
			BeneficiaryID: uuid.NullUUID{UUID: renewingEnrollments[idx].TutorID, Valid: true},
			SourceID:      renewingEnrollments[idx].EnrollmentID,
			SourceType:    database.PaymentsSourceTypeGroupClassEnrollment,
			DueDate:       dueDate,
			Amount:        renewingEnrollments[idx].Price,
			Description:   fmt.Sprintf("Monthly Subscription: %s", renewingEnrollments[idx].Title),
		}

		_ = p.distributor.DistributeGenerateInvoices(ctx, &invoicePayload)
		invoicesGenerated++
	}

	errutil.LogInfo(p.logger, errutil.LogDetails{
		Message: "monthly class billing cycle complete",
		Details: map[string]string{
			"suspended_count":    fmt.Sprint(len(suspendedIDs)),
			"invoices_generated": fmt.Sprint(invoicesGenerated),
		},
	})

	return nil
}

func (p *TaskProcessor) ProcessAutoPayment(ctx context.Context, task *pgqueue.Task) error {
	var payload worker.AutoPayInvoicePayload
	if err := json.Unmarshal(task.Payload, &payload); err != nil {
		return fmt.Errorf("failed to unmarshal autopay payload: %w", err)
	}

	pInvoiceID, err := p.queries.ProcessAutoPayment(ctx, database.ProcessAutoPaymentParams{
		PStudentID:    payload.StudentID,
		PTutorID:      payload.TutorID,
		PEnrollmentID: payload.EnrollmentID,
		PAmount:       payload.Amount,
		PDescription:  payload.Description,
	})
	if err != nil || pInvoiceID == uuid.Nil {
		errutil.LogError(p.logger, errutil.LogDetails{
			Message: "auto-payment failed, student must pay manually",
			Details: map[string]string{
				"error": err.Error(),
			},
		})

		dueDate := time.Now().AddDate(0, 0, 7)
		invoicePayload := worker.InvoiceGenerationPayload{
			UserID:        payload.StudentID,
			BeneficiaryID: uuid.NullUUID{UUID: payload.TutorID, Valid: true},
			SourceID:      payload.EnrollmentID,
			SourceType:    database.PaymentsSourceTypeGroupClassEnrollment,
			DueDate:       dueDate,
			Amount:        payload.Amount,
			Description:   payload.Description,
		}

		_ = p.distributor.DistributeGenerateInvoices(ctx, &invoicePayload)

		return err
	}

	if err := p.queries.ConfirmGroupClassEnrollment(ctx, payload.EnrollmentID); err != nil {
		errutil.LogError(p.logger, errutil.LogDetails{
			Message: "failed to fulfill auto-renewed enrollment",
			Details: map[string]string{
				"error":         err.Error(),
				"student_id":    payload.StudentID.String(),
				"enrollment_id": payload.EnrollmentID.String(),
			},
		})
		return err
	}

	amountInt, _ := stringutil.ConvertStringToInt64(payload.Amount)

	finutils.SendSuccessNotification(p.distributor, p.queries, payload.StudentID, amountInt, database.PaymentsInvoiceStatusPaid, "", p.logger)

	return nil
}

func (p *TaskProcessor) ProcessEnrollmentCleanup(ctx context.Context, task *pgqueue.Task) error {
	expiredStudents, err := p.queries.CancelStudentClassEnrollment(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("failed to fetch expired enrollments: %w", err)
	}

	notifications.Notify(p.distributor, expiredStudents, database.MessagingNotificationTypeClassUnerolled, "Your access to the group class has officially expired. We hope to see you back soon!", p.logger, "")

	return nil
}

func (p *TaskProcessor) ProcessAssignmentReminders(ctx context.Context, task *pgqueue.Task) error {
	upcoming, err := p.queries.ListUpcomingAssignmentsForReminder(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch tomorrow's assignments: %w", err)
	}

	if len(upcoming) == 0 {
		return nil
	}

	var processedIDs []uuid.UUID

	for _, req := range upcoming {
		var msg string
		var usersToNotify []uuid.UUID

		switch req.Status {
		case database.AssignmentsRequestStatusClaimed, database.AssignmentsRequestStatusAwaitingPayment:
			msg = fmt.Sprintf("Reminder: The assignment '%s' is due tomorrow at %s.",
				req.Title, req.DueDate.Format("15:04"))

			usersToNotify = append(usersToNotify, req.StudentID)
			if req.TutorID.Valid {
				usersToNotify = append(usersToNotify, req.TutorID.UUID)
			}
		case database.AssignmentsRequestStatusOpen:
			msg = fmt.Sprintf("Reminder: Your assignment '%s' is due tomorrow but hasn't been claimed by a tutor yet.", req.Title)
			usersToNotify = append(usersToNotify, req.StudentID)
		}

		if len(usersToNotify) > 0 {
			notifications.Notify(
				p.distributor,
				usersToNotify,
				database.MessagingNotificationTypeGeneric,
				msg,
				p.logger,
				"",
			)
		}

		processedIDs = append(processedIDs, req.RequestID)
	}

	err = p.queries.MarkAssignmentReminderAsSent(ctx, processedIDs)
	if err != nil {
		return err
	}

	errutil.LogInfo(p.logger, errutil.LogDetails{
		Message: "assignment notification reminders scheduled",
		Details: map[string]string{
			"count": fmt.Sprint(len(upcoming)),
		},
	})

	return nil
}
