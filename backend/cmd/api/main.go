// Command api starts the Club de Espeleología Katiuskas intranet REST API
// server.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/accounting"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/accounts"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/activities"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/activityresources"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/adminstatus"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/archive"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/areas"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/auth"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/authapi"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/board"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/budgets"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/catalogueclient"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/clubinfo"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/config"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/distributions"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/httpapi"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/library"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/licenses"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/mail"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/material"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/memberships"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/osmmirror"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/places"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/platform/db"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/platform/logging"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/publicplaces"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/publicsite"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/requestcount"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/roles"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/telegram"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/telegrambot"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/tokens"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/transactionfiles"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/userfiles"
	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/users"
)

// startupMessage is what the startup notification says: "🚀 API started", and
// when known which version it is and from when the last commit is (date and time,
// in the server's time zone), e.g. "🚀 API started (version v0.3.6, commit del
// 17-10-2026 12:00)".
func startupMessage(build adminstatus.Build) string {
	return startupMessageIn(build, time.Local)
}

// startupMessageIn is startupMessage with the time zone the commit's time is shown in, which the tests
// give instead of changing the global time.Local (that is read by every goroutine that asks the time).
func startupMessageIn(build adminstatus.Build, zone *time.Location) string {
	var details []string
	if build.Version != "" {
		details = append(details, "version "+build.Version)
	}
	if !build.CommitTime.IsZero() {
		details = append(details, "commit del "+build.CommitTime.In(zone).Format("02-01-2006 15:04"))
	}
	if len(details) == 0 {
		return "🚀 API started"
	}
	return "🚀 API started (" + strings.Join(details, ", ") + ")"
}

func main() {
	logger := logging.New()
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config", "error", err)
		os.Exit(1)
	}

	// Rebuilt now that cfg is available, so every subsequent slog call
	// (including ones below) also gets forwarded to Telegram on error —
	// only "load config" above, which can't reach cfg by definition,
	// misses out.
	telegramSender := telegram.NewSenderFromConfig(cfg.TelegramBotToken, cfg.TelegramLogChatID)
	logger = slog.New(telegram.NewLogHandler(logger.Handler(), telegramSender, slog.LevelError))
	slog.SetDefault(logger)

	// SIGTERM (systemd, docker stop) and SIGINT start an orderly shutdown (see serve) instead of
	// killing the process: the context is cancelled, which also stops the bot and the monitor.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	pool, err := db.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("connect to database", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	telegramConfigured := cfg.TelegramBotToken != "" && cfg.TelegramLogChatID != ""
	// telegramClient is shared between authapi (DMing a magic link to
	// whoever has linked their account) and the bot below — a linked
	// telegram_chat_id can only exist at all because the bot processed a
	// contact share while running, so gating this on the same "fully
	// configured" flag the bot itself uses, rather than just the token,
	// costs nothing in practice.
	var telegramClient authapi.TelegramMessenger
	var botClient *telegram.Client
	if telegramConfigured {
		botClient = telegram.NewClient(cfg.TelegramBotToken)
		telegramClient = botClient
	}

	router, authHandler, usersService, adminStatus, err := buildRouter(cfg, pool, pool, telegramSender, telegramClient)
	if err != nil {
		// buildRouter already logged the specific step that failed.
		os.Exit(1)
	}

	// Reacting to Telegram messages is pointless without a bot token,
	// and every linking attempt has to reach the log channel (see
	// telegrambot.Bot.notifyChannel), so both need to be configured.
	if telegramConfigured {
		bot := telegrambot.New(botClient, usersService, telegramSender, authHandler)
		go bot.Run(ctx)
	}

	// Warns through the same channel as the error logs; with Telegram unconfigured
	// the notices only reach the log, like every other notification.
	go adminstatus.NewMonitor(adminStatus, telegramSender).Run(ctx)

	// Unconditional, same as the login/error-log notifications — this
	// only fires once per process start (not once per request, unlike
	// mutationNotifier/the bot above), so falling through to
	// NoopSender's own info log when Telegram isn't configured is no
	// noisier than logging it directly would have been anyway.
	startupCtx, cancelStartup := context.WithTimeout(ctx, 10*time.Second)
	if err := telegramSender.Send(startupCtx, startupMessage(adminstatus.ReadBuild())); err != nil {
		slog.Error("notify api startup to telegram", "error", err)
	}
	cancelStartup()

	// The requests are counted (per minute, kept in the database) for the activity figures of /admin.
	counter := requestcount.New(pool)
	go counter.Run(ctx)
	adminStatus.SetFlusher(counter)

	slog.Info("starting server", "addr", cfg.HTTPAddr)
	server := &http.Server{Addr: cfg.HTTPAddr, Handler: counter.Middleware(router)}
	if err := serve(ctx, server, shutdownTimeout, func(ctx context.Context) {
		// What the requests that were still going on started in the background, and the counts that
		// are still in memory: the last thing to do before the pool is closed.
		waitWithin(ctx, httpapi.WaitBackground)
		waitWithin(ctx, authHandler.WaitForBackgroundSends)
		if err := counter.Flush(ctx); err != nil {
			slog.Error("store the request counts", "error", err)
		}
	}); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
	slog.Info("stopped")
}

// shutdownTimeout is how long an orderly shutdown may take, all of it: the requests still being
// answered, what they started in the background and the last writes. systemd waits 90 s before it
// kills, and docker-compose.yml asks for 30 s.
const shutdownTimeout = 25 * time.Second

// serve runs the server until it fails or ctx is cancelled (a signal). In that case it shuts it down in
// an orderly way: it stops accepting connections, lets the requests being answered finish, and then
// runs finish with what is left of timeout, to wait for what they started in the background and to store
// what is only in memory. It answers with the error of the server, if it failed, and nil after an
// orderly shutdown (also when the timeout ran out first: that is logged).
func serve(ctx context.Context, server *http.Server, timeout time.Duration, finish func(ctx context.Context)) error {
	failed := make(chan error, 1)
	go func() { failed <- server.ListenAndServe() }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		slog.Error("shut the server down", "error", err)
	}
	finish(shutdownCtx)
	return nil
}

// waitWithin runs wait, which has no way to be interrupted, and gives up when ctx is done.
func waitWithin(ctx context.Context, wait func()) {
	done := make(chan struct{})
	go func() {
		wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		slog.Warn("shutting down without waiting for the background work to end")
	}
}

// pinger is the one method a health check needs — defined locally (the
// same small-interface-per-caller pattern this codebase already uses
// for UserLookup/TelegramMessenger/etc.) since httpapi's own dbPinger
// is unexported. *pgxpool.Pool satisfies this structurally with no
// extra glue.
type pinger interface {
	Ping(ctx context.Context) error
}

// buildRouter wires every domain package's repository/service/handler
// together into the top-level HTTP handler this process serves —
// everything main() used to do inline between opening the pool and
// starting to listen. Pulled out so a test can build the exact same
// composition root against a real (migrated) database and confirm it
// actually assembles and answers sanely, without main()'s own
// process-level concerns (logger setup, os.Exit, starting the Telegram
// bot's long-poll goroutine, the blocking ListenAndServe call itself).
//
// repoPool and health are separate parameters even though production
// passes the same *pgxpool.Pool for both, so a test can hand repoPool a
// transaction instead (db.PGX, the same testutil.NewTx pattern every
// other package's tests already use for isolation) while giving health
// a trivial stub — pgx.Tx has no Ping method of its own to satisfy
// pinger.
func buildRouter(cfg config.Config, repoPool db.PGX, health pinger, telegramSender telegram.Sender, telegramClient authapi.TelegramMessenger) (router http.Handler, authHandler *authapi.Handler, usersService *users.Service, adminStatus *adminstatus.Handler, err error) {
	rolesRepo := roles.NewRepository(repoPool)
	rolesService := roles.NewService(rolesRepo)

	membershipsRepo := memberships.NewRepository(repoPool)
	membershipsService := memberships.NewService(membershipsRepo)

	boardRepo := board.NewRepository(repoPool)
	boardService := board.NewService(boardRepo)

	clubInfoService := clubinfo.NewService(clubinfo.NewRepository(repoPool))
	budgetsService := budgets.NewService(budgets.NewRepository(repoPool))
	transactionFilesStorage, err := transactionfiles.NewStorage(cfg.TransactionFilesRoot)
	if err != nil {
		slog.Error("set up transaction files storage", "error", err, "root", cfg.TransactionFilesRoot)
		return nil, nil, nil, nil, err
	}
	transactionFilesService := transactionfiles.NewService(transactionfiles.NewRepository(repoPool), transactionFilesStorage)
	libraryFilesStorage, err := library.NewStorage(cfg.LibraryFilesRoot)
	if err != nil {
		slog.Error("set up library files storage", "error", err, "root", cfg.LibraryFilesRoot)
		return nil, nil, nil, nil, err
	}
	libraryService := library.NewService(library.NewRepository(repoPool), libraryFilesStorage, rolesService)
	placeFilesStorage, err := places.NewStorage(cfg.PlaceFilesRoot)
	if err != nil {
		slog.Error("set up place files storage", "error", err, "root", cfg.PlaceFilesRoot)
		return nil, nil, nil, nil, err
	}

	licensesRepo := licenses.NewRepository(repoPool)
	licensesService := licenses.NewService(licensesRepo, membershipsService)

	usersRepo := users.NewRepository(repoPool)
	usersService = users.NewService(usersRepo, rolesService, membershipsService, licensesService)
	membershipsService.SetNumberAssigner(usersService)

	// The catalogue of places is either part of this program (it has accounts of its own for whoever acts on
	// it, and tells the users whether a person has authored anything, which keeps them from being
	// deleted) or a project of its own that this program is a client of (CATALOGUE_URL): then the members'
	// requests are forwarded to it, and nothing of the catalogue is served from here.
	var (
		catalogueClient *catalogueclient.Client
		placesService   *places.Service
		areasService    *areas.Service
		accountsService *accounts.Service
		placeLookup     activities.PlaceLookup
	)
	if cfg.CatalogueURL != "" {
		catalogueClient, err = catalogueclient.New(cfg.CatalogueURL, cfg.CatalogueIssuer, cfg.CataloguePrivateKey)
		if err != nil {
			slog.Error("set up the client of the catalogue", "error", err)
			return nil, nil, nil, nil, err
		}
		placeLookup = catalogueClient
	} else {
		accountsService = accounts.NewService(accounts.NewRepository(repoPool))
		placesService = places.NewService(places.NewRepository(repoPool), placeFilesStorage, accountsService)
		areasService = areas.NewService(areas.NewRepository(repoPool), accountsService)
		// No address, or "off", turns the lookup of the zone of a point off (the tests, an offline host).
		if cfg.NominatimURL != "" && cfg.NominatimURL != "off" {
			nominatim := areas.NewNominatim(cfg.NominatimURL) // One client, so its requests are spaced together.
			areasService.WithBoundaries(nominatim).WithGeocoder(nominatim)
		}
		usersService.WithAuthorGuards(placesService, areasService)
		placeLookup = placesService
	}

	tokensRepo := tokens.NewRepository(repoPool)
	tokensService := tokens.NewService(tokensRepo, rolesService)

	authenticator := auth.NewAuthenticator(tokensService)

	activitiesRepo := activities.NewRepository(repoPool)
	activitiesService := activities.NewService(activitiesRepo, licensesService, rolesService, placeLookup)
	if catalogueClient != nil {
		activitiesService.WithPlaceReferences(catalogueClient)
	} else {
		placesService.SetActivities(activitiesService)
	}

	distributionsService := distributions.NewService(distributions.NewRepository(repoPool))

	materialRepo := material.NewRepository(repoPool)
	materialService := material.NewService(materialRepo, rolesService)

	archiveService, err := archive.NewService(cfg.ArchiveRoot)
	if err != nil {
		slog.Error("set up document archive", "error", err, "root", cfg.ArchiveRoot)
		return nil, nil, nil, nil, err
	}

	userFilesService, err := userfiles.NewService(cfg.UserFilesRoot)
	if err != nil {
		slog.Error("set up user files", "error", err, "root", cfg.UserFilesRoot)
		return nil, nil, nil, nil, err
	}

	activityResourcesStorage, err := activityresources.NewStorage(cfg.ActivityResourcesRoot)
	if err != nil {
		slog.Error("set up activity resources storage", "error", err, "root", cfg.ActivityResourcesRoot)
		return nil, nil, nil, nil, err
	}
	activityResourcesRepo := activityresources.NewRepository(repoPool)
	activityResourcesService := activityresources.NewService(activityResourcesRepo, activityResourcesStorage, placeLookup)

	accountingRepo := accounting.NewRepository(repoPool)
	// Deleting a transaction that recorded payments of a distribution undoes them.
	accountingRepo.BeforeDeleteTransaction(func(ctx context.Context, tx db.PGX, transactionID int64) error {
		err := distributions.UndoPaymentsOf(ctx, tx, transactionID)
		if errors.Is(err, distributions.ErrPaymentsNotUndoable) {
			return accounting.ErrTransactionHasDistributionPayments
		}
		return err
	})
	accountingService := accounting.NewService(accountingRepo)

	mailer := mail.NewSenderFromConfig(cfg.SMTPHost, cfg.SMTPPort, cfg.SMTPUsername, cfg.SMTPPassword, cfg.SMTPFrom)

	authHandler = authapi.NewHandler(usersService, rolesService, tokensService, authenticator, mailer, telegramSender, telegramClient, authapi.Options{
		TokenTTL:              cfg.TokenTTL,
		LocalTokenTTL:         cfg.LocalTokenTTL,
		MagicLinkTTL:          cfg.MagicLinkTTL,
		MagicLinkCooldown:     cfg.MagicLinkCooldown,
		TelegramBotDMLinkTTL:  cfg.TelegramBotDMLinkTTL,
		PublicBaseURL:         cfg.PublicBaseURL,
		TelegramBotUsername:   cfg.TelegramBotUsername,
		MagicLinkIPRateLimit:  cfg.MagicLinkIPRateLimit,
		MagicLinkIPRateWindow: cfg.MagicLinkIPRateWindow,
	})

	adminStatus = adminstatus.NewHandler(repoPool, authenticator, adminstatus.Info{
		StartedAt:             time.Now(),
		PublicBaseURL:         cfg.PublicBaseURL,
		SessionTTL:            cfg.TokenTTL,
		LocalSessionTTL:       cfg.LocalTokenTTL,
		MagicLinkTTL:          cfg.MagicLinkTTL,
		MagicLinkCooldown:     cfg.MagicLinkCooldown,
		ImpersonationTTL:      cfg.ImpersonationTokenTTL,
		TelegramBotDMLinkTTL:  cfg.TelegramBotDMLinkTTL,
		SMTPConfigured:        cfg.SMTPHost != "",
		TelegramLogConfigured: cfg.TelegramBotToken != "" && cfg.TelegramLogChatID != "",
		// The bot runs exactly when Telegram is fully configured, which is
		// also when main() hands buildRouter a telegramClient at all.
		TelegramBotRunning:    telegramClient != nil,
		TelegramBotUsername:   cfg.TelegramBotUsername,
		ArchiveRoot:           cfg.ArchiveRoot,
		UserFilesRoot:         cfg.UserFilesRoot,
		ActivityResourcesRoot: cfg.ActivityResourcesRoot,
		TransactionFilesRoot:  cfg.TransactionFilesRoot,
		LibraryFilesRoot:      cfg.LibraryFilesRoot,
		PlaceFilesRoot:        cfg.PlaceFilesRoot,
		DiskAlertPercent:      cfg.DiskAlertPercent,
		OSMMaxAge:             osmMaxAge(cfg),
		CatalogueElsewhere:    cfg.CatalogueURL != "",
	})

	routes := httpapi.Routes{
		Health:            httpapi.NewHealthHandler(health),
		Auth:              authHandler,
		Users:             users.NewHandler(usersService, authenticator, telegramSender),
		Roles:             roles.NewHandler(rolesService, authenticator, usersService, telegramSender),
		Tokens:            tokens.NewHandler(tokensService, authenticator, usersService, cfg.ImpersonationTokenTTL, telegramSender, cfg.PublicBaseURL),
		Memberships:       memberships.NewHandler(membershipsService, authenticator, usersService, telegramSender),
		Licenses:          licenses.NewHandler(licensesService, authenticator, usersService, telegramSender),
		Activities:        activities.NewHandler(activitiesService, authenticator, usersService, telegramSender),
		Material:          material.NewHandler(materialService, authenticator, usersService, telegramSender),
		Distributions:     distributions.NewHandler(distributionsService, authenticator, usersService, telegramSender),
		Board:             board.NewHandler(boardService, authenticator, usersService, telegramSender),
		Archive:           archive.NewHandler(archiveService, authenticator),
		UserFiles:         userfiles.NewHandler(userFilesService, authenticator, usersService),
		ActivityResources: activityresources.NewHandler(activityResourcesService, authenticator, activitiesService, usersService, telegramSender),
		Accounting:        accounting.NewHandler(accountingService, authenticator, usersService, membershipsService, licensesService, telegramSender),
		AdminStatus:       adminStatus,
		ClubInfo:          clubinfo.NewHandler(clubInfoService, authenticator, usersService, telegramSender),
		Budgets:           budgets.NewHandler(budgetsService, authenticator, usersService, telegramSender),
		TransactionFiles:  transactionfiles.NewHandler(transactionFilesService, authenticator, usersService, telegramSender),
		Library:           library.NewHandler(libraryService, authenticator, usersService, telegramSender),
	}
	if catalogueClient != nil {
		routes.Catalogue = catalogueclient.NewProxy(catalogueClient, authenticator, activitiesService)
	} else {
		publicSite, err := publicsite.NewHandler(placesService, cfg.PublicSiteURL, publicsite.Legal{
			Name: cfg.PublicSiteLegalName, Address: cfg.PublicSiteLegalAddress, Email: cfg.PublicSiteLegalEmail,
		}, cfg.PublicRateLimit, cfg.PublicRateWindow)
		if err != nil {
			slog.Error("set up the public site", "error", err, "url", cfg.PublicSiteURL)
			return nil, nil, nil, nil, err
		}
		routes.Places = places.NewHandler(placesService, authenticator, telegramSender)
		routes.Areas = areas.NewHandler(areasService, authenticator, telegramSender)
		routes.OSM = osmmirror.NewHandler(osmmirror.NewService(osmmirror.NewRepository(repoPool)), authenticator)
		routes.PublicPlaces = publicplaces.NewHandler(placesService, authenticator, cfg.PublicRateLimit, cfg.PublicRateWindow)
		routes.PublicSite = publicSite
	}
	router = httpapi.NewRouter(routes)

	return router, authHandler, usersService, adminStatus, nil
}

// osmMaxAge is how old the local mirror of OpenStreetMap may get before the status page calls it a problem.
// With the catalogue elsewhere the mirror is its, not this program's: nothing here loads it and so nothing
// here may complain about it.
func osmMaxAge(cfg config.Config) time.Duration {
	if cfg.CatalogueURL != "" {
		return 0
	}
	return time.Duration(cfg.OSMMirrorMaxAgeDays) * 24 * time.Hour
}
