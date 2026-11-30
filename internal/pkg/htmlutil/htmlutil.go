// Package htmlutil has helper functions for html rendering
package htmlutil

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"qlikrasen/frontend/layouts"
	"qlikrasen/frontend/pages/apperrors"
	"qlikrasen/frontend/pages/marketplace"
	"qlikrasen/frontend/pkg/toast"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"

	"github.com/a-h/templ"
	"github.com/alexedwards/scs/v2"
)

type Pagination struct {
	Page       int
	Limit      int
	Offset     int
	TotalPages int
}

func NewPagination(pageStr string, limit int, total int64) Pagination {
	page := PaginatedPage(pageStr)
	offset := (page - 1) * limit

	totalPages := int((total + int64(limit) - 1) / int64(limit))
	if totalPages > 0 && page > totalPages {
		page = totalPages
	} else if totalPages == 0 {
		page = 1
	}

	return Pagination{
		Page:       page,
		Limit:      limit,
		Offset:     offset,
		TotalPages: totalPages,
	}
}

// PaginatedPage retrieves the current page number from a string, defaulting to 1.
func PaginatedPage(pageStr string) int {
	currentPage, err := strconv.Atoi(pageStr)
	if err != nil || currentPage < 1 {
		currentPage = 1
	}
	return currentPage
}

// EncodeCursor creates a URL-safe base64 string from a timestamp and a UUID.
func EncodeCursor(t time.Time, id string) string {
	raw := fmt.Sprintf("%s|%s", t.Format(time.RFC3339Nano), id)
	return base64.URLEncoding.EncodeToString([]byte(raw))
}

// DecodeCursor extracts the timestamp and UUID from the base64 string.
func DecodeCursor(encoded string) (time.Time, string, bool) {
	if encoded == "" {
		return time.Time{}, "", false
	}
	decoded, err := base64.URLEncoding.DecodeString(encoded)
	if err != nil {
		return time.Time{}, "", false
	}
	parts := strings.Split(string(decoded), "|")
	if len(parts) != 2 {
		return time.Time{}, "", false
	}
	t, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return time.Time{}, "", false
	}
	return t, parts[1], true
}

// HtmxRedirect performs HTMX redirect
func HtmxRedirect(w http.ResponseWriter, r *http.Request, path string) {
	if r.Header.Get("HX-Request") != "" {
		w.Header().Set("HX-Redirect", path)
		w.WriteHeader(http.StatusOK)
		return
	}

	http.Redirect(w, r, path, http.StatusSeeOther)
}

// RenderPages renders a templ component with a parent layout.
func RenderPages(w http.ResponseWriter, r *http.Request, parent, children templ.Component) {
	ctx := templ.WithChildren(r.Context(), children)
	if err := parent.Render(ctx, w); err != nil {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
	}
}

// RenderComponent renders a component either as a full page (when not an HTMX request)
// or just the component (when it's an HTMX request).
func RenderComponent(w http.ResponseWriter, r *http.Request, sm *scs.SessionManager, children templ.Component) {
	isHxRequest := r.Header.Get("HX-Request") == "true"
	isHxHistory := r.Header.Get("HX-History-Restore-Request") == "true"

	if isHxRequest && !isHxHistory {
		if err := children.Render(r.Context(), w); err != nil {
			errutil.BadRequestResponse(w, err.Error())
		}
	} else {
		var flash, ftype string
		if sm != nil {
			flash = sm.PopString(r.Context(), "flash")
			ftype = sm.PopString(r.Context(), "flash_type")
		}
		user, ok := securityutils.GetUserFromContext(r.Context())
		if !ok {
			errutil.UnauthorisedResponse(w)
			return
		}

		parent := layouts.Private(user.Role, stringutil.ProjectName(), flash, ftype)

		RenderPages(w, r, parent, children)
	}
}

func RenderTutorApplication(w http.ResponseWriter, r *http.Request, children templ.Component) {
	RenderPages(w, r, layouts.TutorApply("Tutor Apllication", "", ""), children)
}

type MarketplaceParams struct {
	Tab         string
	Search      string
	Day         string
	Category    string
	Sort        string
	CurrentPage int
	TotalPages  int
}

func RenderMarketplace(w http.ResponseWriter, r *http.Request, sm *scs.SessionManager, grid templ.Component, p MarketplaceParams) {
	isHTMX := r.Header.Get("HX-Request") == "true"
	isHxHistory := r.Header.Get("HX-History-Restore-Request") == "true"
	target := r.Header.Get("HX-Target")

	if isHTMX && !isHxHistory && target == "marketplace-grid-container" {
		gridContent := marketplace.MarketplaceGridContent(p.Tab, p.Search, p.Day, p.Category, p.Sort, p.CurrentPage, p.TotalPages, grid)
		gridContent.Render(r.Context(), w)

		filterBar := marketplace.MarketplaceFilterBar(p.Tab, p.Search, p.Day, p.Sort, p.Category, true)
		filterBar.Render(r.Context(), w)
		return
	}

	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	pageContent := marketplace.MarketplacePage(user.Role, p.Tab, p.Search, p.Day, p.Category, p.Sort, p.CurrentPage, p.TotalPages, grid)

	if isHTMX && !isHxHistory {
		pageContent.Render(r.Context(), w)
		return
	}

	flash := ""
	ftype := ""
	if sm != nil {
		flash = sm.PopString(r.Context(), "flash")
		ftype = sm.PopString(r.Context(), "flash_type")
	}

	parent := layouts.MarketplaceLayout(stringutil.ProjectName(), user.Role, p.Tab, flash, ftype)
	RenderPages(w, r, parent, pageContent)
}

func RenderChatRoom(w http.ResponseWriter, r *http.Request, sm *scs.SessionManager, children templ.Component) {
	isHxRequest := r.Header.Get("HX-Request") == "true"
	isHxHistory := r.Header.Get("HX-History-Restore-Request") == "true"

	if isHxRequest && !isHxHistory {
		if err := children.Render(r.Context(), w); err != nil {
			errutil.BadRequestResponse(w, err.Error())
		}
	} else {
		flash := ""
		ftype := ""
		if sm != nil {
			flash = sm.PopString(r.Context(), "flash")
			ftype = sm.PopString(r.Context(), "flash_type")
		}

		parent := layouts.ChatLayout(stringutil.ProjectName()+" - Chat", flash, ftype)
		RenderPages(w, r, parent, children)
	}
}

// RedirectLoginPath determines the login redirect path based on user role and status.
func RedirectLoginPath(role database.IdentityUserRole) string {
	var redirectPath string

	switch role {
	case database.IdentityUserRoleAdmin:
		redirectPath = "/dashboard/admin"
	case database.IdentityUserRoleSupport:
		redirectPath = "/dashboard/support"
	case database.IdentityUserRoleTutor:
		redirectPath = "/dashboard/tutor"
	default:
		redirectPath = "/dashboard/student"
	}

	return redirectPath
}

// WrapOOB is a handy utility to wrap any component for an HTMX Out-of-Band swap
func WrapOOB(targetSelector string, c templ.Component) templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		_, _ = io.WriteString(w, `<div hx-swap-oob="afterbegin:`+targetSelector+`">`)
		err := c.Render(ctx, w)
		_, _ = io.WriteString(w, `</div>`)
		return err
	})
}

// RenderToString converts a Templ component into a string for WebSocket payloads.
func RenderToString(ctx context.Context, c templ.Component) (string, error) {
	buf := new(bytes.Buffer)
	if err := c.Render(ctx, buf); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// RenderSuccessWithContent renders a main component into the requesting HTMX target
// and includes a success toast as an Out-of-Band (OOB) update.
//
// Used when we have to replace the current UI (e.g., replacing a form with a
// "Success" message card) while also notifying the user via a toast.
func RenderSuccessWithContent(w http.ResponseWriter, r *http.Request, main templ.Component, message string) {
	res := templ.Join(
		main,
		WrapOOB("#toast-container", toast.Toast(message, "success")),
	)
	RenderComponent(w, r, nil, res)
}

// RenderSuccessAndClearTarget performs Out-of-Band (OOB) updates and clears the
// requesting HTMX target by sending no main content.
//
// Used during modal submissions where the modal (the target) should disappear after a request,
// but specific parts of the page (like a table row) need to be updated via OOB.
func RenderSuccessAndClearTarget(w http.ResponseWriter, r *http.Request, message string, oobComponents ...templ.Component) {
	allComponents := append(oobComponents, WrapOOB("#toast-container", toast.Toast(message, "success")))

	res := templ.Join(allComponents...)

	RenderComponent(w, r, nil, res)
}

// RenderHTMXError sets the HX-Reswap header to "none" and renders an error toast (OOB).
// This prevents the target element from being emptied or replaced on failure.
func RenderHTMXError(w http.ResponseWriter, r *http.Request, message string, errCode int) {
	w.Header().Set("HX-Reswap", "none")
	w.WriteHeader(errCode)
	RenderComponent(w, r, nil, WrapOOB("#toast-container", toast.Toast(message, "error")))
}

// RenderHTMXConflict is a specific helper for your versioning/optimistic locking errors.
func RenderHTMXConflict(w http.ResponseWriter, r *http.Request) {
	RenderHTMXError(w, r, "Conflict: This record was modified by another user. Please refresh.", http.StatusConflict)
}

func Render404ErrorPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)

	appName := stringutil.ProjectName()

	RenderPages(w, r, layouts.ErrorPage(appName), apperrors.Error404())
}

func Render403ErrorPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)

	appName := stringutil.ProjectName()

	RenderPages(w, r, layouts.ErrorPage(appName), apperrors.Error403())
}

func RenderBlockedPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)

	appName := stringutil.ProjectName()
	RenderPages(w, r, layouts.ErrorPage(appName), apperrors.ErrorBlocked())
}

func RenderDeletedPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)

	appName := stringutil.ProjectName()
	RenderPages(w, r, layouts.ErrorPage(appName), apperrors.ErrorDeleted())
}
