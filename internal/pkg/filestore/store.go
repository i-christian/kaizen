// Package filestore provides a unified abstraction for file storage operations.
//
// It supports multiple backends, including local disk storage and S3-compatible
// object storage (AWS S3, DigitalOcean Spaces, MinIO). The package is designed
// to be environmentally aware, allowing seamless switching between local
// development and cloud production environments via configuration.
package filestore

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"qlikrasen/internal/pkg/envutil"
	"qlikrasen/internal/pkg/errutil"
)

// StorageType defines storage types supported by application
type StorageType string

const (
	StorageS3   StorageType = "cloud"
	StorageDisk StorageType = "local"
)

type UploadSubDir string

const (
	GenericSubDir     = "generic"
	AssignmentsSubDir = "assignments"
	MarketSubDir      = "market"
	AvatarSubDir      = "avatar"
	CoursesSubDir     = "courses"
	UploadTutorSubDir = "tutor_applications"
)

// FileStorage defines the interface for file storage operations.
// Implementations of this interface are responsible for saving, retrieving,
// and deleting files from a persistent storage medium i.e disk or amazon S3 buckets.
type FileStorage interface {
	// Save writes the content of the provided io.Reader to the specified path.
	Save(ctx context.Context, file io.Reader, path string) (size int64, err error)

	// Get retrieves the content of the file at the specified path.
	// It returns an io.Reader from which the file's content can be read.
	Get(ctx context.Context, path string) (io.ReadCloser, error)

	// Delete removes files from storage.
	Delete(ctx context.Context, paths []string) (successCount, failureCount int, err error)
}

// SetUpFileStorage initializes the storage provider based on env config
func SetUpFileStorage(logger *slog.Logger) (FileStorage, error) {
	storageType := StorageType(envutil.GetEnvOrFile("STORAGE_TYPE"))
	var store FileStorage
	var err error

	switch storageType {
	case StorageS3:
		accessKey := envutil.GetEnvOrFile("S3_ACCESS_KEY")
		secretKey := envutil.GetEnvOrFile("S3_SECRET_KEY")
		endpoint := envutil.GetEnvOrFile("S3_ENDPOINT")
		region := envutil.GetEnvOrFile("S3_REGION")
		bucket := envutil.GetEnvOrFile("S3_BUCKET")

		store, err = NewS3Storage(accessKey, secretKey, endpoint, region, bucket)
		if err != nil {
			errutil.LogError(logger, errutil.LogDetails{
				Message: "Failed to initialize S3 storage",
				Details: map[string]string{"error": err.Error()},
			})
			os.Exit(1)
		}

		errutil.LogInfo(logger, errutil.LogDetails{
			Message: "Initialised S3 File storage",
			Details: map[string]string{
				"bucket": bucket,
			},
		})

	case StorageDisk:
		uploadsDir := envutil.GetEnvOrFile("UPLOADS_DIR")
		if uploadsDir == "" {
			uploadsDir = "./data/uploads" // Dev
		}

		if err = os.MkdirAll(uploadsDir, 0o755); err != nil {
			errutil.LogError(logger, errutil.LogDetails{
				Message: "failed to create base uploads directory",
				Details: map[string]string{
					"error": err.Error(),
					"path":  uploadsDir,
				},
			})
			os.Exit(1)
		} else {
			errutil.LogInfo(logger, errutil.LogDetails{
				Message: "created uploads directory",
				Details: map[string]string{
					"path": uploadsDir,
				},
			})
		}

		subDirsToCreate := []string{"assignments", "market", "avatar", "courses", "tutor_applications"}

		for _, subDir := range subDirsToCreate {
			fullPath := filepath.Join(uploadsDir, subDir)
			if err := os.MkdirAll(fullPath, 0o755); err != nil {
				errutil.LogError(logger, errutil.LogDetails{
					Message: "Failed to create subdirectory within uploads",
					Details: map[string]string{
						"path":  fullPath,
						"error": err.Error(),
					},
				})
				os.Exit(1)
			}
		}

		store, err = NewDiskStorage(uploadsDir, logger)
		if err != nil {
			errutil.LogError(logger, errutil.LogDetails{
				Message: "Failed to initialize disk storage",
				Details: map[string]string{
					"error": err.Error(),
				},
			})
			os.Exit(1)
		}

		errutil.LogInfo(logger, errutil.LogDetails{
			Message: "Initilised disk file storage",
			Details: map[string]string{
				"path": uploadsDir,
			},
		})

	default:
		return nil, errors.New("storage initialisation failed: wrong storage option in environment variable")
	}

	return store, nil
}
