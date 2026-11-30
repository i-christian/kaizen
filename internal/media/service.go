// Package media provides file upload, storage, retrieval, and access control
// services for the application.
package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/disintegration/imaging"
	"github.com/google/uuid"

	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/filestore"
)

// AccessProvider defines domain-specific authorization logic.
type AccessProvider interface {
	// Purpose returns the media.file_purpose this provider handles.
	Purpose() database.MediaFilePurpose

	// CanAccess verifies whether userID may access the file.
	CanAccess(ctx context.Context, userID uuid.UUID, referenceID uuid.UUID) (bool, error)
}

// MediaService manages file storage, metadata persistence,
// authorization delegation, and async processing.
type MediaService struct {
	db              *database.Queries
	store           filestore.FileStorage
	logger          *slog.Logger
	taskDistributor worker.Distributor
	maxFileSize     int64

	accessProviders map[database.MediaFilePurpose]AccessProvider
}

// NewMediaService creates a new MediaService instance.
func NewMediaService(db *database.Queries, store filestore.FileStorage, logger *slog.Logger, td worker.Distributor, maxSize int64) *MediaService {
	return &MediaService{
		db:              db,
		store:           store,
		logger:          logger,
		taskDistributor: td,
		maxFileSize:     maxSize,
		accessProviders: make(map[database.MediaFilePurpose]AccessProvider),
	}
}

// RegisterAccessProvider registers a domain authorization provider.
func (s *MediaService) RegisterAccessProvider(provider AccessProvider) {
	s.accessProviders[provider.Purpose()] = provider
}

// Upload streams a file to storage, records metadata,
// performs deduplication, and triggers async processing.
func (s *MediaService) Upload(
	ctx context.Context,
	userID uuid.UUID,
	purpose database.MediaFilePurpose,
	referenceID uuid.UUID,
	reader io.Reader,
	fileName string,
	uploadSubdir string,
	contentType string,
) (database.MediaFile, error) {
	if reader == nil {
		return database.MediaFile{}, errutil.ErrInvalidFile
	}

	if (purpose == database.MediaFilePurposeMarketThumbnail || purpose == database.MediaFilePurposeUserAvatar) && strings.HasPrefix(contentType, "image/") {
		img, err := imaging.Decode(reader)
		if err != nil {
			return database.MediaFile{}, fmt.Errorf("failed to decode image for thumbnail: %w", err)
		}

		thumb := imaging.Fill(img, 1280, 720, imaging.Center, imaging.Lanczos)
		buf := new(bytes.Buffer)

		if err := imaging.Encode(buf, thumb, imaging.JPEG); err != nil {
			return database.MediaFile{}, fmt.Errorf("failed to encode thumbnail: %w", err)
		}

		reader = buf
		contentType = "image/jpeg"

		ext := filepath.Ext(fileName)
		if ext != "" {
			fileName = strings.TrimSuffix(fileName, ext) + ".jpg"
		} else {
			fileName = fileName + ".jpg"
		}
	}

	hasher := sha256.New()
	storageKey := s.generateStorageKey(userID, uploadSubdir, fileName)

	size, err := s.store.Save(ctx, io.TeeReader(reader, hasher), storageKey)
	if err != nil {
		return database.MediaFile{}, fmt.Errorf("file storage save failed: %w", err)
	}

	if size > s.maxFileSize {
		s.cleanupStorage(ctx, storageKey)
		return database.MediaFile{}, fmt.Errorf("file exceeds max size")
	}

	checksum := hex.EncodeToString(hasher.Sum(nil))

	existing, err := s.db.GetDuplicateFile(ctx, database.GetDuplicateFileParams{
		Checksum:    checksum,
		UploaderID:  userID,
		Purpose:     purpose,
		ReferenceID: referenceID,
	})

	if err == nil {
		s.cleanupStorage(ctx, storageKey)
		return database.MediaFile{
			FileID:      existing.FileID,
			UploaderID:  existing.UploaderID,
			Purpose:     existing.Purpose,
			ReferenceID: existing.ReferenceID,
			FileName:    existing.FileName,
			FilePath:    existing.FilePath,
			MimeType:    existing.MimeType,
			SizeBytes:   existing.SizeBytes,
			Checksum:    existing.Checksum,
			IsDeleted:   existing.IsDeleted,
			Version:     existing.Version,
			CreatedAt:   existing.CreatedAt,
			UpdatedAt:   existing.UpdatedAt,
		}, nil
	}

	if !errors.Is(err, sql.ErrNoRows) {
		s.cleanupStorage(ctx, storageKey)
		return database.MediaFile{}, err
	}

	file, err := s.db.CreateFile(ctx, database.CreateFileParams{
		FileName:    fileName,
		FilePath:    storageKey,
		MimeType:    contentType,
		SizeBytes:   size,
		Checksum:    checksum,
		UploaderID:  userID,
		Purpose:     purpose,
		ReferenceID: referenceID,
	})
	if err != nil {
		s.cleanupStorage(ctx, storageKey)
		return database.MediaFile{}, err
	}

	return file, nil
}

// GetFileWithAuth retrieves file and validates access.
func (s *MediaService) GetFileWithAuth(ctx context.Context, fileID uuid.UUID, userID uuid.UUID, userRole database.IdentityUserRole) (io.ReadCloser, *database.GetFileByIDRow, error) {
	f, err := s.db.GetFileByID(ctx, fileID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, errutil.ErrFilesNotFound
		}
		return nil, nil, err
	}

	file := &f
	if !s.authorize(ctx, file, userID, userRole) {
		return nil, nil, errutil.ErrNotPermitted
	}

	stream, streamErr := s.getStream(ctx, file.FilePath)

	return stream, file, streamErr
}

// authorize checks ownership or delegates to domain provider.
func (s *MediaService) authorize(ctx context.Context, file *database.GetFileByIDRow, userID uuid.UUID, userRole database.IdentityUserRole) bool {
	if file.UploaderID == userID || userRole == database.IdentityUserRoleAdmin || userRole == database.IdentityUserRoleSupport {
		return true
	}

	if file.Purpose == database.MediaFilePurposeMarketThumbnail || file.Purpose == database.MediaFilePurposeUserAvatar {
		return true
	}

	provider, ok := s.accessProviders[file.Purpose]
	if !ok {
		return false
	}

	allowed, err := provider.CanAccess(ctx, userID, file.ReferenceID)
	if err != nil {
		s.logger.Warn("access provider error", "error", err)
		return false
	}

	return allowed
}

// getStream retrieves file stream from storage.
func (s *MediaService) getStream(ctx context.Context, filePath string) (io.ReadCloser, error) {
	stream, err := s.store.Get(ctx, filePath)
	if err != nil {
		errutil.LogError(s.logger, errutil.LogDetails{
			Message: "file missing in storage",
			Details: map[string]string{
				"path":  filePath,
				"error": err.Error(),
			},
		})
		return nil, err
	}

	return stream, nil
}

func (s *MediaService) generateStorageKey(userID uuid.UUID, uploadSubDir, fileName string) string {
	ext := filepath.Ext(fileName)

	dir := "generic"
	if uploadSubDir != "" {
		dir = uploadSubDir
	}

	return filepath.Join(dir, userID.String(), uuid.New().String()+ext)
}

func (s *MediaService) cleanupStorage(ctx context.Context, key string) {
	_, _, err := s.store.Delete(ctx, []string{key})
	if err != nil {
		errutil.LogWarn(s.logger, errutil.LogDetails{
			Message: "storage cleanup failed",
			Details: map[string]string{
				"key":   key,
				"error": err.Error(),
			},
		})
	}
}

// PurgeDeletedFiles removal of soft-deleted database files in store.
func (s *MediaService) PurgeDeletedFiles(ctx context.Context, batchSize int) (int, error) {
	expiredFiles, err := s.db.GetExpiredDeletedFiles(ctx, int32(batchSize))
	if err != nil {
		return 0, err
	}

	if len(expiredFiles) == 0 {
		return 0, nil
	}

	var keysToDelete []string
	var idsToHardDelete []uuid.UUID

	for idx := range expiredFiles {
		keysToDelete = append(keysToDelete, expiredFiles[idx].FilePath)

		idsToHardDelete = append(idsToHardDelete, expiredFiles[idx].FileID)
	}

	err = s.deleteStorageFiles(ctx, keysToDelete)
	if err != nil {
		return 0, fmt.Errorf("physical storage deletion failed: %w", err)
	}

	err = s.db.HardDeleteFiles(ctx, idsToHardDelete)
	if err != nil {
		return 0, fmt.Errorf("hard delete from db failed: %w", err)
	}

	return len(idsToHardDelete), nil
}

func (s *MediaService) deleteStorageFiles(ctx context.Context, paths []string) error {
	success, failed, err := s.store.Delete(ctx, paths)
	if err != nil {
		return fmt.Errorf("physical storage deletion failed: %w", err)
	} else {
		errutil.LogInfo(s.logger, errutil.LogDetails{
			Message: "files deleted",
			Details: map[string]string{
				"success": fmt.Sprintf("%d", success),
				"failed":  fmt.Sprintf("%d", failed),
			},
		})
	}

	return nil
}
