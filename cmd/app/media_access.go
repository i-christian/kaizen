package main

import (
	"log/slog"

	"kaizen/internal/assignments"
	"kaizen/internal/bg/worker"
	"kaizen/internal/database"
	"kaizen/internal/identity/tutor"
	"kaizen/internal/marketplace"
	"kaizen/internal/media"
	"kaizen/internal/pkg/filestore"
)

// newMediaModule creates MediaService and registers all domain access providers.
func newMediaModule(db *database.Queries, store filestore.FileStorage, logger *slog.Logger, td worker.Distributor, maxFileSize int64) *media.MediaService {
	svc := media.NewMediaService(db, store, logger, td, maxFileSize)

	svc.RegisterAccessProvider(
		tutor.NewQualificationAccessProvider(db),
	)

	svc.RegisterAccessProvider(
		assignments.NewAttachmentAccessProvider(db),
	)
	svc.RegisterAccessProvider(
		assignments.NewSubmissionAccessProvider(db),
	)

	svc.RegisterAccessProvider(marketplace.NewPreviewAccessProvider())
	svc.RegisterAccessProvider(marketplace.NewAssetAccessProvider(db))

	return svc
}
