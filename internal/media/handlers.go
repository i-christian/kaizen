package media

import (
	"errors"
	"net/http"

	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/httputil"
	"qlikrasen/internal/pkg/securityutils"

	"github.com/google/uuid"
)

type MediaHandler struct {
	service       *MediaService
	maxUploadSize int64
}

func NewMediaHandler(svc *MediaService, maxSize int64) *MediaHandler {
	return &MediaHandler{service: svc, maxUploadSize: maxSize}
}

func (h *MediaHandler) Download(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	fileID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		errutil.BadRequestResponse(w, "invalid file id")
		return
	}

	stream, info, err := h.service.GetFileWithAuth(r.Context(), fileID, user.UserID, database.IdentityUserRole(user.Role))
	if err != nil {
		if errors.Is(err, errutil.ErrRecordNotFound) {
			errutil.NotFoundResponse(w)
		} else if errors.Is(err, errutil.ErrNotPermitted) {
			errutil.NotPermittedResponse(w, err)
		} else {
			errutil.BadServerErrResponse(w, errutil.ErrGenericError.Error())
		}

		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to get file",
			Details: map[string]string{
				"error": err.Error(),
			},
		})

		return
	}
	defer stream.Close()

	httputil.StreamFile(w, stream, info.FileName, info.MimeType, info.SizeBytes)
}
