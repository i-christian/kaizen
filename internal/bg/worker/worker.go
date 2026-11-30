// Package worker provides mechanisms for executing background tasks.
package worker

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"time"

	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/envutil"
	"qlikrasen/internal/pkg/errutil"

	"github.com/google/uuid"
	"github.com/i-christian/pgqueue"
)

const (
	TaskSendEmail            = "task:send:email"
	TaskDailyMaintenance     = "task:daily:maintenance"
	TaskSystemHealthCheck    = "task:monitor:health_check"
	TaskVerifyPayments       = "task:verify:payments"
	TaskVerifyPayouts        = "task:verify:payouts"
	TaskLogAudit             = "task:add:auditLog"
	TaskExportData           = "task:export:data"
	TaskGenerateInvoices     = "task:finance:generate_invoices"
	TaskProcessPayment       = "task:payment:confirm"
	TaskCreateNotification   = "task:create:notification"
	TaskReleaseEscrow        = "task:finance:release_escrow"
	TaskBookingReminder      = "task:booking:reminder"
	TaskExpireAssignments    = "task:assignments:expire"
	TaskCancelMissedBookings = "task:booking:sweep_missed"
	TaskMaterializeNewClass  = "task:tutoring:materialize_new_class"
	TaskMaterializeClasses   = "task:tutoring:materialize_classes"
	TaskMonthlyClassBilling  = "task:tutoring:monthly_class_billing"
	TaskProcessAutoPayment   = "task:tutoring:process_autopay"
	TaskEnrollmentCleanup    = "task:tutoring:expire_cancelled_classes"
	TaskAssignmentReminder   = "task:assignments:reminder"
	TaskGroupClassAutoClose  = "task:tutoring:class_auto_close"
)

type DailyMaintencePayload struct {
	Description string
}

type MonitoringPayload struct {
	Description string
}

type EmailPayload struct {
	TemplateFile string         `json:"template_file"`
	UserID       uuid.UUID      `json:"user_id"`
	Recipient    string         `json:"recipient"`
	Data         map[string]any `json:"data"`
}

type AuditPayload struct {
	ActorID    uuid.UUID                         `json:"actor_id"`
	ActionType database.MessagingAuditActionType `json:"action_type"`
	TargetID   uuid.NullUUID                     `json:"target_id"`
	IPAddress  string                            `json:"ip_adress"`
	Details    json.RawMessage                   `json:"details"`
}

type InvoiceGenerationPayload struct {
	UserID        uuid.UUID                   `json:"user_id"`        // The Payer
	BeneficiaryID uuid.NullUUID               `json:"beneficiary_id"` // The Receiver (Tutor), can be null for platform
	SourceID      uuid.UUID                   `json:"source_id"`
	SourceType    database.PaymentsSourceType `json:"source_type"`
	DueDate       time.Time                   `json:"due_date"`
	Amount        string                      `json:"amount"`
	Description   string                      `json:"description"`
}

type WebHookPaymentPayload struct {
	EventType        string                           `json:"event_type"`
	Status           string                           `json:"status"`
	PaymentMethod    database.PaymentsPaymentProvider `json:"payment_method"`
	ChargeID         string                           `json:"charge_id"`
	InvoiceID        uuid.UUID                        `json:"invoice_id"`
	InvoiceCreatedAt time.Time                        `json:"invoice_created_at"`
	Currency         string                           `json:"currency"`
}

type NotificationPayload struct {
	UserIDs []uuid.UUID                        `json:"user_id"`
	Type    database.MessagingNotificationType `json:"type"`
	Message string                             `json:"message"`
	Link    string                             `json:"link,omitzero"`
}

type VerifyPaymentPayload struct {
	Description string `json:"description"`
}

type VerifyPayoutPayload struct {
	Description string `json:"description"`
}

type ThumbnailPayload struct {
	FileID     uuid.UUID `json:"file_id"`
	StorageKey string    `json:"storage_key"`
}

type ReleaseEscrowPayload struct {
	Description string `json:"description"`
}

type BookingReminderPayload struct {
	Description string `json:"description"`
}

type ExpireAssignmentsPayload struct {
	Description string `json:"description"`
}

type CancelMissedBookingsPayload struct {
	Description string `json:"description"`
}

type MonthlyClassBillingPayload struct {
	Description string `json:"description"`
}

type MaterializeNewClassPayload struct {
	ClassID uuid.UUID `json:"class_id"`
}

type MaterializeClassesPayload struct {
	Description string `json:"description"`
}

type AutoPayInvoicePayload struct {
	StudentID    uuid.UUID `json:"student_id"`
	TutorID      uuid.UUID `json:"tutor_id"`
	EnrollmentID uuid.UUID `json:"enrollment_id"`
	Amount       string    `json:"amount"`
	Description  string    `json:"description"`
}

type EnrollmentCleanupPayload struct {
	Description string `json:"description"`
}

type AssignmentReminderPayload struct {
	Description string `json:"description"`
}

type GroupClassAutoClosePayload struct {
	Description string `json:"description"`
}

// Distributor defines how to send tasks to the queue
type Distributor interface {
	DistributeSendEmail(ctx context.Context, payload *EmailPayload, opts ...pgqueue.EnqueueOption) error
	DistributeLogAudit(ctx context.Context, payload *AuditPayload, opts ...pgqueue.EnqueueOption) error
	DistributeGenerateInvoices(ctx context.Context, payload *InvoiceGenerationPayload, opts ...pgqueue.EnqueueOption) error
	DistributeProcessPayment(ctx context.Context, payload *WebHookPaymentPayload, opts ...pgqueue.EnqueueOption) error
	DistributeCreateNotification(ctx context.Context, payload *NotificationPayload, opts ...pgqueue.EnqueueOption) error
	DistributeMaterializeNewClass(ctx context.Context, payload *MaterializeNewClassPayload, opts ...pgqueue.EnqueueOption) error
	DistributeClassAutoPayment(ctx context.Context, payload *AutoPayInvoicePayload, opts ...pgqueue.EnqueueOption) error
}

// TaskDistributor implements Distributor
type TaskDistributor struct {
	Client *pgqueue.Client
	logger *slog.Logger
}

// NewTaskDistributor initilises queue client and metrics structs
func NewTaskDistributor(db *sql.DB, logger *slog.Logger) *TaskDistributor {
	client, err := pgqueue.NewClient(
		db,
		pgqueue.WithCleanupConfig(0, pgqueue.DeleteStrategy),
		pgqueue.WithRescueConfig(10*time.Minute, 20*time.Minute),
		pgqueue.WithCronEnabled(),
	)
	if err != nil {
		errutil.LogError(logger, errutil.LogDetails{
			Message: "Failed to initialise pgqueue",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		os.Exit(1)
	}

	return &TaskDistributor{
		Client: client,
		logger: logger,
	}
}

// QueueChecker wraps the TaskDistributor to satisfy the monitor's health check interface.
type QueueChecker struct {
	Distributor *TaskDistributor
}

// Ping checks if the queue is responsive by requesting its current stats.
func (q *QueueChecker) Ping(ctx context.Context) error {
	err := q.Distributor.Client.Ping(ctx)
	if err != nil {
		return fmt.Errorf("queue stats failed: %w", err)
	}
	return nil
}

func (d *TaskDistributor) DistributeSendEmail(ctx context.Context, payload *EmailPayload, opts ...pgqueue.EnqueueOption) error {
	err := d.Client.Enqueue(ctx, TaskSendEmail, payload, pgqueue.WithPriority(pgqueue.HighPriority))
	if err != nil {
		return fmt.Errorf("failed to enqueue email task: %w", err)
	}

	return nil
}

func (d *TaskDistributor) DistributeLogAudit(ctx context.Context, payload *AuditPayload, opts ...pgqueue.EnqueueOption) error {
	if envutil.GetEnvOrFile("ENV") == "testing" {
		return nil
	}

	err := d.Client.Enqueue(ctx, TaskLogAudit, payload, opts...)
	if err != nil {
		return fmt.Errorf("failed to enqueue audit log task: %w", err)
	}

	return nil
}

func (d *TaskDistributor) DistributeGenerateInvoices(ctx context.Context, payload *InvoiceGenerationPayload, opts ...pgqueue.EnqueueOption) error {
	err := d.Client.Enqueue(ctx, TaskGenerateInvoices, payload, opts...)
	if err != nil {
		return fmt.Errorf("failed to enqueue invoice generation task: %w", err)
	}

	return nil
}

func (d *TaskDistributor) DistributeProcessPayment(ctx context.Context, payload *WebHookPaymentPayload, opts ...pgqueue.EnqueueOption) error {
	err := d.Client.Enqueue(ctx, TaskProcessPayment, payload, pgqueue.WithMaxRetries(6), pgqueue.WithPriority(pgqueue.HighPriority))
	if err != nil {
		return fmt.Errorf("failed to enqueue payment confirmation task: %w", err)
	}

	return nil
}

func (d *TaskDistributor) DistributeCreateNotification(
	ctx context.Context,
	payload *NotificationPayload,
	opts ...pgqueue.EnqueueOption,
) error {
	if envutil.GetEnvOrFile("ENV") == "testing" {
		return nil
	}

	err := d.Client.Enqueue(ctx, TaskCreateNotification, payload, opts...)
	if err != nil {
		return fmt.Errorf("failed to enqueue notification task: %w", err)
	}

	return nil
}

func (d *TaskDistributor) DistributeMaterializeNewClass(ctx context.Context, payload *MaterializeNewClassPayload, opts ...pgqueue.EnqueueOption) error {
	err := d.Client.Enqueue(ctx, TaskMaterializeNewClass, payload, pgqueue.WithPriority(pgqueue.HighPriority))
	if err != nil {
		return fmt.Errorf("failed to enqueue materialize new class task: %w", err)
	}

	return nil
}

func (d *TaskDistributor) DistributeClassAutoPayment(ctx context.Context, payload *AutoPayInvoicePayload, opts ...pgqueue.EnqueueOption) error {
	err := d.Client.Enqueue(ctx, TaskProcessAutoPayment, payload)
	if err != nil {
		return fmt.Errorf("failed to enqueue class auto payment task: %w", err)
	}

	return nil
}
