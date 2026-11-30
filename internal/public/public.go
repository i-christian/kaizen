package public

import (
	"log/slog"
	"net/http"

	"qlikrasen/frontend/layouts"
	"qlikrasen/frontend/pages/home"
	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/form"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/stringutil"

	"github.com/alexedwards/scs/v2"
)

type PublicHandler struct {
	logger         *slog.Logger
	queries        *database.Queries
	sessionManager *scs.SessionManager
	distributor    worker.Distributor
}

// NewPublicHandler creates and returns a new public service instance
func NewPublicHandler(logger *slog.Logger, scs *scs.SessionManager, dis worker.Distributor, q *database.Queries) *PublicHandler {
	return &PublicHandler{
		logger:         logger,
		sessionManager: scs,
		distributor:    dis,
		queries:        q,
	}
}

// HomePage renders the landing page
func (p *PublicHandler) HomePage(w http.ResponseWriter, r *http.Request) {
	flash := p.sessionManager.PopString(r.Context(), "flash")

	appName := stringutil.ProjectName()
	shortName := stringutil.ShortName()

	htmlutil.RenderPages(
		w,
		r,
		layouts.PublicLayout(appName, shortName, "Find Expert Tutors", flash),
		home.LandingPage(),
	)
}

// ContactPage renders the contact information page
func (p *PublicHandler) ContactPage(w http.ResponseWriter, r *http.Request) {
	appName := stringutil.ProjectName()
	shortName := stringutil.ShortName()
	contactPhone := stringutil.SupportPhone()
	contactEmail := stringutil.SupportEmail()

	htmlutil.RenderPages(
		w,
		r,
		layouts.PublicLayout(appName, shortName, "Contact Us", ""),
		home.ContactPage(contactPhone, contactEmail),
	)
}

// PrivacyPage renders the privacy policy
func (p *PublicHandler) PrivacyPage(w http.ResponseWriter, r *http.Request) {
	appName := stringutil.CapitaliseString(stringutil.ProjectName())
	shortName := stringutil.ShortName()
	supportEmail := stringutil.SupportEmail()
	lastUpdated := stringutil.LegalLastUpdated()

	htmlutil.RenderPages(
		w, r,
		layouts.PublicLayout(appName, shortName, "Privacy Policy", ""),
		home.PrivacyPage(appName, supportEmail, lastUpdated),
	)
}

// TermsPage renders the terms of use
func (p *PublicHandler) TermsPage(w http.ResponseWriter, r *http.Request) {
	appName := stringutil.CapitaliseString(stringutil.ProjectName())
	shortName := stringutil.ShortName()
	supportEmail := stringutil.SupportEmail()
	lastUpdated := stringutil.LegalLastUpdated()

	htmlutil.RenderPages(
		w, r,
		layouts.PublicLayout(appName, shortName, "Terms of Use", ""),
		home.TermsPage(appName, supportEmail, lastUpdated),
	)
}

// FaqPage renders the frequently asked questions
func (p *PublicHandler) FaqPage(w http.ResponseWriter, r *http.Request) {
	appName := stringutil.CapitaliseString(stringutil.ProjectName())
	shortName := stringutil.ShortName()

	htmlutil.RenderPages(
		w, r,
		layouts.PublicLayout(appName, shortName, "FAQ", ""),
		home.FaqPage(appName),
	)
}

// SubmitContact handles the POST request from the contact form
func (p *PublicHandler) SubmitContact(w http.ResponseWriter, r *http.Request) {
	f, err := form.New(r)
	if err != nil {
		htmlutil.RenderComponent(w, r, nil, home.ContactError(errutil.ErrUnexpectedError.Error()))
		return
	}

	name := f.Get("name")
	email := f.Get("email")
	subject := f.Get("subject")
	message := f.Get("message")
	f.MinLength("name", 2)
	f.MaxLength("name", 40)
	f.MinLength("email", 5)
	f.MaxLength("email", 50)
	f.MinLength("message", 10)
	f.MaxLength("message", 1000)

	f.Required("name", "email", "subject", "message")
	f.IsEmail("email")
	if !f.Valid() {
		htmlutil.RenderHTMXError(w, r, "Fill out all missing fields or Check your email address.", http.StatusOK)
		return
	}

	tickID, tickTime, err := stringutil.NewUUIDv7()
	if err != nil {
		htmlutil.RenderHTMXError(w, r, errutil.ErrGenericError.Error(), http.StatusOK)
		return

	}

	err = p.queries.CreateSupportTicket(r.Context(), database.CreateSupportTicketParams{
		TicketID:  tickID,
		Name:      name,
		Email:     email,
		Subject:   subject,
		Message:   message,
		CreatedAt: tickTime,
	})
	if err != nil {
		errutil.LogError(p.logger, errutil.LogDetails{
			Message: "failed to save support ticket",
			Details: map[string]string{"error": err.Error(), "email": email},
		})

		htmlutil.RenderComponent(w, r, nil, home.ContactError("We couldn't save your message. Please try again later."))
		return
	}

	htmlutil.RenderComponent(w, r, nil, home.ContactSuccess())
}
