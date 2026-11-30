package mediautil

import (
	"errors"
	"log/slog"
	"net/http"

	"qlikrasen/internal/database"
	"qlikrasen/internal/media"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/httputil"
	"qlikrasen/internal/pkg/securityutils"

	"github.com/a-h/templ"
	"github.com/google/uuid"
)

// UploadContext tells the helper how to route and render this specific file upload.
type UploadContext struct {
	Purpose       database.MediaFilePurpose
	FormFieldName string
	UploadSubDir  string

	GetReferenceID func(r *http.Request) (uuid.UUID, error)

	RenderSuccess func(file database.MediaFile) templ.Component
	RenderError   func(err error) templ.Component
}

func PerformStreamingUpload(w http.ResponseWriter, r *http.Request, logger *slog.Logger, svc *media.MediaService, maxSize int64, cfg UploadContext) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		handleHTMXError(w, r, cfg, errors.New("unauthorized: please log in"))
		return
	}

	refID, err := cfg.GetReferenceID(r)
	if err != nil {
		errutil.LogError(logger, errutil.LogDetails{
			Message: "failed to get reference ID",
			Details: map[string]string{
				"error": err.Error(),
			},
		})

		handleHTMXError(w, r, cfg, errors.New("invalid reference context"))
		return
	}

	stream, fileName, contentType, err := httputil.ExtractFileStream(w, r, maxSize, cfg.FormFieldName)
	if err != nil {
		errutil.LogError(logger, errutil.LogDetails{
			Message: "failed to read html body stream",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		handleHTMXError(w, r, cfg, errors.New("upload failed: unsupported file type or file too is big"))
		return
	}

	file, err := svc.Upload(
		r.Context(),
		user.UserID,
		cfg.Purpose,
		refID,
		stream,
		fileName,
		cfg.UploadSubDir,
		contentType,
	)
	if err != nil {
		errutil.LogError(logger, errutil.LogDetails{
			Message: "failed to upload file",
			Details: map[string]string{
				"error": err.Error(),
			},
		})

		handleHTMXError(w, r, cfg, errors.New("upload failed: "+errutil.ErrGenericError.Error()))
		return
	}

	if cfg.RenderSuccess != nil {
		htmlutil.RenderComponent(w, r, nil, cfg.RenderSuccess(file))
	} else {
		w.WriteHeader(http.StatusOK)
	}
}

// handleHTMXError safely executes the error renderer or falls back to a standard error
func handleHTMXError(w http.ResponseWriter, r *http.Request, cfg UploadContext, err error) {
	if cfg.RenderError != nil {
		htmlutil.RenderComponent(w, r, nil, cfg.RenderError(err))
		return
	}
	errutil.BadRequestResponse(w, err.Error())
}
