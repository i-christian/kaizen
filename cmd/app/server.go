package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"qlikrasen/internal/assignments"
	"qlikrasen/internal/bg/jobs"
	"qlikrasen/internal/bg/processor"
	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/db"
	"qlikrasen/internal/finance/payments"
	"qlikrasen/internal/finance/wallet"
	"qlikrasen/internal/identity/admin"
	"qlikrasen/internal/identity/auth"
	"qlikrasen/internal/identity/settings"
	"qlikrasen/internal/identity/student"
	"qlikrasen/internal/identity/support"
	"qlikrasen/internal/identity/tutor"
	"qlikrasen/internal/marketplace"
	"qlikrasen/internal/media"
	"qlikrasen/internal/messaging/alerting"
	"qlikrasen/internal/messaging/chat"
	"qlikrasen/internal/messaging/disputes"
	"qlikrasen/internal/messaging/meetings"
	"qlikrasen/internal/messaging/notifications"
	"qlikrasen/internal/messaging/reviews"
	"qlikrasen/internal/pkg/envutil"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/filestore"
	"qlikrasen/internal/pkg/mailer"
	"qlikrasen/internal/pkg/monitor"
	"qlikrasen/internal/pkg/paychangu"
	"qlikrasen/internal/pkg/safego"
	"qlikrasen/internal/pkg/stringutil"
	"qlikrasen/internal/pkg/sysconfig"
	"qlikrasen/internal/public"
	"qlikrasen/internal/router"
	"qlikrasen/internal/tutoring"
)

func (app *application) serve(dbConn *sql.DB, dbConnStr string) error {
	fileStorage, err := filestore.SetUpFileStorage(app.logger)
	if err != nil {
		errutil.LogError(app.logger, errutil.LogDetails{
			Message: "fatal: failed to initialize system storage",
			Details: map[string]string{"error": err.Error()},
		})
		os.Exit(1)
	}

	notifHub := notifications.NewHub(app.queries)
	safego.Run(app.logger, func() {
		notifHub.Run()
	})

	mailer, err := mailer.New(
		app.config.mail.sandBoxID,
		app.config.mail.isSandbox,
		app.config.mail.token,
		app.config.mail.senderName,
		app.config.mail.senderEmail,
	)
	if err != nil {
		errutil.LogError(app.logger, errutil.LogDetails{
			Message: "failed to setup mail service",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
	}

	sysCache := sysconfig.NewCache(app.queries, app.logger)
	if err := sysCache.Load(context.Background()); err != nil {
		errutil.LogError(app.logger, errutil.LogDetails{
			Message: "fatal: failed to initialize system settings cache",
			Details: map[string]string{"error": err.Error()},
		})
		os.Exit(1)
	}

	paychangu := paychangu.NewPayChangu(envutil.GetEnvOrFile("PAYCHANGU_SECRET_KEY"))
	taskDistributor := worker.NewTaskDistributor(dbConn, app.logger)
	supportEmail := envutil.GetEnvOrFile("SUPPORT_EMAIL")
	if supportEmail == "" {
		supportEmail = "support@tutordue.com"
	}

	appAlerter := &alerting.WorkerAlerter{
		Distributor:  taskDistributor,
		SupportEmail: supportEmail,
		AppName:      stringutil.ProjectName(),
	}

	alertCfg := monitor.AlertConfig{
		SupportEmail:     supportEmail,
		ErrorRateTrigger: 10.0,
		Cooldown:         60 * time.Minute,
	}

	appMonitor := monitor.New(stringutil.ProjectName(), app.config.version, appAlerter, alertCfg)

	dbChecker := &db.DBChecker{DB: dbConn}
	appMonitor.RegisterCheck("postgres", dbChecker)

	queueChecker := &worker.QueueChecker{Distributor: taskDistributor}
	appMonitor.RegisterCheck("pgqueue", queueChecker)

	safego.Run(app.logger, func() {
		appMonitor.StartDailyReset(context.Background())
	})

	mediaSvc := newMediaModule(app.queries, fileStorage, app.logger, taskDistributor, app.config.maxFileSize)
	taskProcessor := processor.NewTaskProcessor(app.logger, dbConn, dbConnStr, taskDistributor, 5, app.queries, sysCache, paychangu, mailer, mediaSvc, notifHub, appMonitor)

	err = taskProcessor.Start()
	if err != nil {
		errutil.LogError(app.logger, errutil.LogDetails{
			Message: "pgqueue: failed to start  task worker",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		os.Exit(1)
	}

	err = jobs.RegisterAll(taskDistributor.Client)
	if err != nil {
		errutil.LogError(app.logger, errutil.LogDetails{
			Message: "pgqueue: failed to start  task cron jobs",
			Details: map[string]string{
				"error": err.Error(),
			},
		})
		os.Exit(1)
	}

	meetSrv := meetings.NewMeetingService(meetings.MeetingConfig{
		APIKey:     app.config.meet.apiKey,
		APISecret:  app.config.meet.apiSecret,
		LiveKitURL: app.config.meet.livekitURL,
	}, 4*time.Hour, uint32(sysCache.Get().MaxVideoConferenceCapacity), dbConn, app.queries, app.logger, app.sessionManager, taskDistributor)

	meetH := meetings.NewMeetingHandler(meetSrv)
	aS := auth.NewAuthService(dbConn, app.queries, app.logger, app.sessionManager, app.googleOauth, taskDistributor, sysCache)
	aH := auth.NewAuthHandler(aS, app.logger)
	pH := public.NewPublicHandler(app.logger, app.sessionManager, taskDistributor, app.queries)
	adminS := admin.NewAdminService(dbConn, app.queries, app.logger, app.sessionManager, sysCache, taskDistributor, appMonitor)
	adminH := admin.NewAdminHandler(adminS)
	setS := settings.NewSettingsService(dbConn, app.queries, app.logger, app.sessionManager, taskDistributor, 30)
	suppSvr := support.NewSupportService(dbConn, app.queries, app.logger, app.sessionManager, taskDistributor)
	suppH := support.NewSupportHandler(meetSrv, suppSvr)
	setH := settings.NewSettingsHandler(setS)
	notifS := notifications.NewNotificationService(app.queries, app.sessionManager)
	notifH := notifications.NewNotificationHandler(notifS, notifHub, app.logger)
	chatSrv := chat.NewChatService(app.queries, app.sessionManager, taskDistributor, app.logger, notifHub)
	chatH := chat.NewChatHandler(chatSrv)
	revSvr := reviews.NewReviewService(app.queries, app.logger, app.sessionManager)
	revH := reviews.NewReviewHandler(revSvr)
	dispSrv := disputes.NewDisputeService(app.queries, app.logger, app.sessionManager, taskDistributor)
	dispH := disputes.NewDisputeHandler(dispSrv)
	tutorS := tutor.NewTutorService(dbConn, app.queries, app.logger, app.sessionManager, mediaSvc, taskDistributor, sysCache)
	tutorH := tutor.NewTutorHandler(tutorS)
	mediaH := media.NewMediaHandler(mediaSvc, int64(app.config.maxFileSize))
	paySrv := payments.NewPaymentService(dbConn, app.queries, app.logger, app.sessionManager, sysCache, paychangu, taskDistributor)
	payH := payments.NewPaymentHandler(paySrv)
	walletSrv := wallet.NewWalletService(dbConn, app.queries, app.logger, app.sessionManager, paychangu, taskDistributor)
	walletH := wallet.NewWalletHandler(walletSrv)
	stdSvr := student.NewStudentService(dbConn, app.queries, app.logger, app.sessionManager, taskDistributor)
	stdH := student.NewStudentHandler(stdSvr)
	tutoringSrv := tutoring.NewTutoringService(dbConn, app.queries, app.logger, sysCache, app.sessionManager, mediaSvc, taskDistributor)
	tutoringH := tutoring.NewTutoringHandler(tutoringSrv)
	markSrv := marketplace.NewMarketplaceService(dbConn, app.queries, app.logger, app.sessionManager, taskDistributor, mediaSvc)
	marketPlaceH := marketplace.NewMarketplaceHandler(markSrv)
	assigSrv := assignments.NewAssignmentService(dbConn, app.queries, app.logger, app.sessionManager, taskDistributor, sysCache, mediaSvc)
	assigH := assignments.NewAssignmentHandler(assigSrv)

	routeConfig := &router.RoutesConfig{
		SessionManager: app.sessionManager,
		Domain:         app.config.domain,
		Rps:            app.config.limiter.rps,
		Burst:          app.config.limiter.burst,
		LimiterEnabled: app.config.limiter.enabled,
		AppMonitor:     appMonitor,
	}
	r := router.RegisterRoutes(routeConfig, pH, aH, adminH, suppH, setH, revH, dispH, notifH, chatH, meetH, mediaH, walletH, payH, tutorH, stdH, tutoringH, marketPlaceH, assigH)

	srv := &http.Server{
		Addr:        fmt.Sprintf(":%d", app.config.port),
		Handler:     r,
		IdleTimeout: time.Minute,
		ReadTimeout: 20 * time.Second,
		// WriteTimeout: 40 * time.Second, // disabled for notification events
		ErrorLog: slog.NewLogLogger(app.logger.Handler(), slog.LevelError),
	}

	shutdownError := make(chan error)
	go func() {
		app.logger.Info(fmt.Sprintf("application version: %s", app.config.version))
		app.logger.Info(fmt.Sprintf("server starting on http://localhost:%d", app.config.port), "env", app.config.env)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			shutdownError <- err
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-shutdownError:
		return err
	case <-quit:
		app.logger.Info("Shutting down server")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		return fmt.Errorf("graceful shutdown failed: %w", err)
	}

	app.logger.Info("Completing background tasks...")
	taskDistributor.Client.Close()
	taskProcessor.Shutdown(ctx)

	app.logger.Info("Graceful shutdown complete")

	return nil
}
