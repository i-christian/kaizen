package alerting

import (
	"context"
	"fmt"

	"qlikrasen/internal/bg/worker"

	"github.com/google/uuid"
)

// WorkerAlerter implements monitor.Alerter using the app's task distributor.
type WorkerAlerter struct {
	Distributor  *worker.TaskDistributor
	SupportEmail string
	AppName      string
}

// NotifySupport satisfies the monitor.Alerter interface.
func (a *WorkerAlerter) NotifySupport(ctx context.Context, subject, templateFile string, data map[string]any) error {
	if data == nil {
		data = make(map[string]any)
	}

	data["Subject"] = subject
	data["AppName"] = a.AppName

	payload := &worker.EmailPayload{
		TemplateFile: templateFile,
		UserID:       uuid.Nil,
		Recipient:    a.SupportEmail,
		Data:         data,
	}

	if err := a.Distributor.DistributeSendEmail(ctx, payload); err != nil {
		return fmt.Errorf("failed to enqueue monitor alert: %w", err)
	}

	return nil
}
