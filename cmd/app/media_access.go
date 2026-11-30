package main

import (
	"log/slog"

	"qlikrasen/internal/assignments"
	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/identity/tutor"
	"qlikrasen/internal/marketplace"
	"qlikrasen/internal/media"
	"qlikrasen/internal/pkg/filestore"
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
