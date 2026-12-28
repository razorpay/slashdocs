package server

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"
	"golang.org/x/sync/singleflight"

	"github.com/razorpay/slashdocs/api/internal/auth"
	"github.com/razorpay/slashdocs/api/internal/googlegroups"
	"github.com/razorpay/slashdocs/api/internal/kvevents"
	"github.com/razorpay/slashdocs/api/internal/notifications"
	"github.com/razorpay/slashdocs/api/internal/repo"
	"github.com/razorpay/slashdocs/api/internal/safety"
	"github.com/razorpay/slashdocs/api/internal/webhooks"
)

// Config holds static configuration for the server.
type Config struct {
	Environment  string
	AppOrigin    string
	RenderOrigin string
	// PreviousOrigins are app origins that this deployment used before. A
	// request to one of them is sent to AppOrigin (see movedOriginMiddleware).
	PreviousOrigins []string
	OIDC            auth.OIDC
	// PreviousOIDCIssuers are issuer URLs that OIDC used before. A user whose
	// identity key came from one of them moves to the key of OIDC.Issuer.
	PreviousOIDCIssuers []string
	OIDCProviderName    string
	SessionSecret       string
	AllowedOAuthDomains []string
	// Deployment is "public" or "org". OrgName labels the org in UI copy.
	Deployment string
	OrgName    string
	// DefaultDocPermission is the role granted to the "anyone" principal on
	// newly created documents when the request does not override it via the
	// default_permission form field. repo.RoleNone means private: no grant.
	DefaultDocPermission      repo.Role
	Featured                  []FeaturedSection
	GitHubClientID            string
	GitHubClientSecret        string
	GoogleGroupsEnabled       bool
	GoogleGroupsMembershipTTL time.Duration
	GoogleGroupsRetryCooldown time.Duration
	// DisableLabels is a temporary rollout switch. It defaults to false so
	// programmatic users of server.New retain the existing feature set unless
	// the application entrypoint explicitly disables labels.
	DisableLabels bool
}

// Server wraps the gin engine.
type Server struct {
	engine             *gin.Engine
	closeStreams       context.CancelFunc
	notificationWorker *notifications.Worker
	webhookWorker      *webhooks.Worker
}

type readinessCheck struct {
	name string
	fn   func(context.Context) error
}

type dependencies struct {
	notificationSenders  map[string]notifications.Sender
	approvalWebhook      *webhooks.Endpoint
	authenticator        auth.Authenticator
	repository           repo.Repository
	stateStore           auth.LoginStateStore
	oidc                 auth.OIDC
	previousOIDCIssuers  []string
	oidcProviderName     string
	sessionSecret        string
	appOrigin            string
	renderOrigin         string
	allowedOAuthDomains  []string
	deployment           string
	orgName              string
	defaultDocPermission repo.Role
	featured             []FeaturedSection
	readinessChecks      []readinessCheck
	documentKVEvents     kvevents.Subscriber
	// streams ends when the server stops, and the event streams of
	// documents with it.
	streams              context.Context
	githubOAuth          *oauth2.Config
	githubHTTPClient     *http.Client
	githubAccessChecks   *singleflight.Group
	anchorFollows        *followers
	placements           *placementDocs
	googleGroupsEnabled  bool
	googleGroupDirectory googlegroups.GoogleGroupDirectory
	googleGroupResolver  *googlegroups.Resolver
	labelsEnabled        bool
	slackSigningSecret   string
	slackUnfurler        notifications.Unfurler
	previousOrigins      []string
	frontend             fs.FS
	// frontendBuild names the build of frontend. The pages of another build
	// load again.
	frontendBuild string
	// safety asks whether a write describes a security incident or holds a
	// secret. It is nil when the check is off.
	safety *safety.Checker
}

// Option configures the Server.
type Option func(*dependencies)

func WithAuthenticator(a auth.Authenticator) Option {
	return func(d *dependencies) { d.authenticator = a }
}

// WithNotificationSenders starts the notification worker when at least one
// provider is configured. The map key names the provider.
func WithNotificationSenders(senders map[string]notifications.Sender) Option {
	return func(d *dependencies) { d.notificationSenders = senders }
}

// WithSlackLinkPreviews serves Slack link previews at POST /v1/slack/events.
// signingSecret verifies that Slack sent each event.
func WithSlackLinkPreviews(signingSecret string, unfurler notifications.Unfurler) Option {
	return func(d *dependencies) { d.slackSigningSecret, d.slackUnfurler = signingSecret, unfurler }
}

func (s *Server) RunCommentNotifications(ctx context.Context) {
	if s.notificationWorker != nil {
		s.notificationWorker.Run(ctx)
	}
}

// WithApprovalWebhook posts approval events to the endpoint. The repository
// must queue them (postgres.Store.EnableApprovalEvents).
func WithApprovalWebhook(endpoint webhooks.Endpoint) Option {
	return func(d *dependencies) { d.approvalWebhook = &endpoint }
}

func (s *Server) RunApprovalWebhooks(ctx context.Context) {
	if s.webhookWorker != nil {
		s.webhookWorker.Run(ctx)
	}
}

func WithRepository(r repo.Repository) Option { return func(d *dependencies) { d.repository = r } }

// WithFrontend serves the web app from fsys instead of the embedded build.
func WithFrontend(fsys fs.FS) Option { return func(d *dependencies) { d.frontend = fsys } }

func WithGoogleGroupDirectory(directory googlegroups.GoogleGroupDirectory) Option {
	return func(d *dependencies) { d.googleGroupDirectory = directory }
}

// WithDocumentKVEvents supplies the process-wide persisted-event broker used
// by document KV SSE streams.
func WithDocumentKVEvents(events kvevents.Subscriber) Option {
	return func(d *dependencies) { d.documentKVEvents = events }
}

func WithStateStore(st auth.LoginStateStore) Option {
	return func(d *dependencies) { d.stateStore = st }
}

func WithReadinessCheck(name string, fn func(context.Context) error) Option {
	return func(d *dependencies) {
		if name != "" && fn != nil {
			d.readinessChecks = append(d.readinessChecks, readinessCheck{name: name, fn: fn})
		}
	}
}

// denyAllAuthenticator rejects every request. It is the default authenticator,
// so a server constructed without WithAuthenticator denies all requests instead
// of silently trusting them.
type denyAllAuthenticator struct{}

func (denyAllAuthenticator) Authenticate(_ *http.Request) (*auth.Principal, error) {
	return nil, auth.ErrUnauthorized
}

// New constructs and returns a configured Server. The authenticator defaults to
// one that denies every request, and a repository must be supplied via
// WithRepository outside of tests.
func New(cfg Config, opts ...Option) *Server {
	gin.SetMode(gin.ReleaseMode)
	deps := dependencies{
		anchorFollows:        &followers{pending: map[string]bool{}},
		placements:           &placementDocs{docs: map[string]*placementDoc{}},
		authenticator:        denyAllAuthenticator{},
		stateStore:           auth.NewStateStore(),
		oidc:                 cfg.OIDC,
		previousOIDCIssuers:  cfg.PreviousOIDCIssuers,
		oidcProviderName:     cfg.OIDCProviderName,
		sessionSecret:        cfg.SessionSecret,
		appOrigin:            cfg.AppOrigin,
		renderOrigin:         cfg.RenderOrigin,
		allowedOAuthDomains:  cfg.AllowedOAuthDomains,
		deployment:           cfg.Deployment,
		orgName:              cfg.OrgName,
		defaultDocPermission: cfg.DefaultDocPermission,
		featured:             cfg.Featured,
		githubHTTPClient:     http.DefaultClient,
		githubAccessChecks:   new(singleflight.Group),
		googleGroupsEnabled:  cfg.GoogleGroupsEnabled,
		labelsEnabled:        !cfg.DisableLabels,
		previousOrigins:      cfg.PreviousOrigins,
		frontend:             embeddedFrontend(),
	}
	if cfg.GitHubClientID != "" && cfg.GitHubClientSecret != "" && cfg.AppOrigin != "" {
		deps.githubOAuth = &oauth2.Config{
			ClientID: cfg.GitHubClientID, ClientSecret: cfg.GitHubClientSecret,
			//nolint:gosec // G101 matches on the "access_token" path segment; these are GitHub's public OAuth endpoint URLs, not credentials.
			Endpoint:    oauth2.Endpoint{AuthURL: "https://github.com/login/oauth/authorize", TokenURL: "https://github.com/login/oauth/access_token"},
			RedirectURL: strings.TrimRight(cfg.AppOrigin, "/") + "/v1/integrations/github/callback",
			Scopes:      []string{"repo", "read:user"},
		}
	}
	for _, opt := range opts {
		opt(&deps)
	}
	deps.frontendBuild = frontendBuild(deps.frontend)
	// Missing storage is a startup wiring bug, not a recoverable request error.
	if deps.repository == nil {
		panic("server.New: repository is required (use server.WithRepository)")
	}
	if deps.documentKVEvents == nil {
		// Do not create an unowned background broker for programmatic callers.
		deps.documentKVEvents = unavailableDocumentKVEvents{}
	}
	if deps.googleGroupsEnabled && deps.googleGroupDirectory != nil {
		deps.googleGroupResolver = googlegroups.NewResolver(googlegroups.ResolverConfig{
			Store: deps.repository, Directory: deps.googleGroupDirectory,
			TTL: cfg.GoogleGroupsMembershipTTL, RetryCooldown: cfg.GoogleGroupsRetryCooldown,
			Observer: observeGoogleGroupMembership,
		})
	}
	r := gin.New()
	r.RedirectTrailingSlash = false
	r.Use(requestIDMiddleware())
	if cfg.Environment != envTest {
		r.Use(accessLogMiddleware())
	}
	r.Use(recoveryMiddleware())
	r.Use(requestBodyMiddleware())
	r.Use(prometheusMiddleware())
	if len(cfg.PreviousOrigins) > 0 && cfg.AppOrigin != "" {
		r.Use(movedOriginMiddleware(cfg.AppOrigin, cfg.PreviousOrigins))
	}
	s := &Server{engine: r}
	deps.streams, s.closeStreams = context.WithCancel(context.Background())
	s.addWorkers(deps)
	s.routes(deps)
	return s
}

// addWorkers builds the outbox workers that the dependencies configure.
func (s *Server) addWorkers(deps dependencies) {
	if len(deps.notificationSenders) > 0 {
		store, ok := deps.repository.(notifications.Store)
		if !ok {
			panic("notification sender requires an outbox store")
		}
		s.notificationWorker = &notifications.Worker{Store: store, Senders: deps.notificationSenders, AppOrigin: deps.appOrigin}
		if deps.googleGroupResolver != nil {
			s.notificationWorker.ResolvePrincipal = deps.googleGroupResolver.Resolve
		}
	}
	if deps.approvalWebhook != nil {
		store, ok := deps.repository.(webhooks.Store)
		if !ok {
			panic("approval webhook requires an outbox store")
		}
		s.webhookWorker = webhooks.NewWorker(store, *deps.approvalWebhook)
	}
}

type unavailableDocumentKVEvents struct{}

func (unavailableDocumentKVEvents) Subscribe(context.Context, string) (<-chan repo.DocumentKVEvent, func(), error) {
	return nil, func() {}, errors.New("repository does not support document KV event streaming")
}

func (unavailableDocumentKVEvents) Relay(context.Context, repo.DocumentKVEvent) error {
	return errors.New("repository does not support document KV event streaming")
}

func (s *Server) Handler() http.Handler { return s.engine }

// CloseStreams ends the open event streams of documents, so that a server
// that stops does not wait for them. An HTTP server does not wait for a
// WebSocket at all: register this with http.Server.RegisterOnShutdown. The
// viewers connect again, to a server that runs.
func (s *Server) CloseStreams() { s.closeStreams() }

func (s *Server) routes(deps dependencies) {
	h := handlers{deps: deps}
	s.engine.GET("/.well-known/slashdocs.json", h.discovery)
	s.engine.GET("/.well-known/aidocs.json", h.discovery) // pre-rename path
	s.engine.GET("/.well-known/oauth-protected-resource", h.mcpProtectedResourceMetadata)
	s.engine.GET("/.well-known/oauth-protected-resource/mcp", h.mcpProtectedResourceMetadata)
	s.engine.GET("/.well-known/oauth-authorization-server", h.mcpAuthorizationServerMetadata)
	s.engine.POST("/oauth/register", h.mcpRegisterClient)
	s.engine.POST("/oauth/token", h.mcpToken)
	mcpOAuth := s.engine.Group("/oauth", requireAuth(deps.authenticator, deps.appOrigin, deps.googleGroupResolver))
	mcpOAuth.GET("/authorize", h.mcpAuthorize)
	mcpOAuth.POST("/authorize", h.mcpAuthorize)
	registerMCPRoutes(s.engine, deps)
	s.engine.GET("/commit.txt", h.commitTXT)
	s.engine.GET("/version.json", h.versionJSON)
	s.engine.GET("/install.sh", h.installScript)
	s.engine.GET("/skills/:name/SKILL.md", h.downloadSkill)
	s.engine.GET("/cli/:os/:arch", h.downloadCLI)
	s.engine.GET("/cli/bridge/:os/:arch", h.downloadBridgeCLI)
	registerAPIDocsRoutes(s.engine, deps)
	s.engine.GET("/v/:id/:version_id", h.renderVersion)
	s.engine.GET("/print/:id/:version_id", h.renderPrintVersion)
	registerFrontendRoutes(s.engine, h)

	s.engine.GET("/livez", h.livez)
	s.engine.GET("/readyz", h.readyz)

	v1 := s.engine.Group("/v1")
	v1.GET("/config", h.config)
	// The /auth/google/* paths predate generic OIDC support and stay
	// registered so existing Google redirect URIs, CLIs, and bookmarks keep
	// working; /auth/oidc/* is the provider-neutral spelling.
	v1.GET("/auth/google/start", h.oauthStart)
	v1.GET("/auth/google/callback", h.oauthCallback)
	v1.GET("/auth/oidc/start", h.oauthStart)
	v1.GET("/auth/oidc/callback", h.oauthCallback)
	v1.POST("/auth/cli/exchange", h.cliExchange)
	v1.POST("/auth/logout", h.logout)
	// Slack link previews. Public, because Slack cannot sign in. Every request
	// must carry a valid Slack signature instead (see verifySlackSignature).
	if deps.slackUnfurler != nil {
		v1.POST("/slack/events", verifySlackSignature(deps.slackSigningSecret, time.Now), h.slackEvents)
	}

	// These routes read a document. A public deployment also serves them to
	// anonymous readers of a document that is shared with anyone.
	readerAuth := requireAuth(deps.readerAuthenticator(), deps.appOrigin, deps.googleGroupResolver)
	reader := v1.Group("", readerAuth)
	reader.GET("/documents/:id", h.getDocument)
	reader.GET("/documents/:id/versions", h.listVersions)
	// A browser that follows live edits asks for the changes when the event
	// of an operation does not carry it, or when it missed an event. A read
	// of the source at a seq costs as much as a read of the changes does, so
	// the two share one budget.
	followLimit := activityRateLimit(1200)
	reader.GET("/documents/:id/changes", followLimit, h.documentChanges)
	reader.GET("/documents/:id/versions/:version_id", h.getVersion)
	reader.GET("/documents/:id/versions/:version_id/html", followLimit, h.getVersionHTML)
	reader.POST("/documents/:id/versions/:version_id/render-token", h.createRenderToken)
	reader.POST("/documents/:id/versions/:version_id/print-token", h.createPrintToken)
	reader.GET("/documents/:id/comments", h.listComments)
	reader.GET("/documents/:id/kv", h.listDocumentKV)
	reader.GET("/documents/:id/kv/events", h.streamDocumentKVEvents)
	// Separate budgets: presence reports and cursor moves must not starve
	// other activity. A moving cursor reports about 12 times a second. The
	// live connection reports them too, from the same budgets.
	presenceLimit := newActivityLimit(60)
	cursorLimit := newActivityLimit(1200)
	v1.GET("/documents/:id/live", refuseOverWebSocket, readerAuth, h.documentLive(presenceLimit, cursorLimit))

	// Every route below requires authentication.
	authed := v1.Group("", requireAuth(deps.authenticator, deps.appOrigin, deps.googleGroupResolver))
	activityLimit := activityRateLimit(60)
	// A decision can start the seal of the open version, which writes a
	// blob. Decisions have their own budget, so that other activity and
	// typing never block them.
	decisionLimit := activityRateLimit(60)
	// An editor writes many operations a second.
	opsLimit := activityRateLimit(1200)
	// A comment update changes the body or the status of a comment, or moves
	// a point comment. The server moves text anchors itself, off the request
	// (followLater). Comment updates have their own budget, so that other
	// activity does not block them.
	commentLimit := activityRateLimit(300)
	// A highlight write is one click or key of a reader, and a create can
	// trim older highlights. It has a budget of its own, so that other
	// activity does not block it.
	highlightLimit := activityRateLimit(300)
	// A change of access wakes the open streams of each document that it
	// affects, and a change of a folder wakes all open streams.
	accessLimit := activityRateLimit(30)
	// One read of the inbox can read many pages: it skips the items of
	// documents that the caller can no longer read.
	inboxLimit := activityRateLimit(60)
	authed.GET("/me", h.me)
	authed.GET("/me/inbox", inboxLimit, h.inbox)
	authed.GET("/users", h.searchUsers)
	authed.GET("/google-groups", h.searchGoogleGroups)
	authed.GET("/auth/cli/credentials", h.listCLICredentials)
	authed.DELETE("/auth/cli/credentials/:id", h.revokeCLICredential)
	authed.POST("/service-accounts", h.createServiceAccount)
	authed.GET("/service-accounts", h.listServiceAccounts)
	authed.PATCH("/service-accounts/:id", h.patchServiceAccount)
	authed.POST("/service-accounts/:id/keys", h.createServiceAccountKey)
	authed.GET("/service-accounts/:id/keys", h.listServiceAccountKeys)
	authed.DELETE("/service-accounts/:id/keys/:key_id", h.revokeServiceAccountKey)
	authed.POST("/service-accounts/:id/transfer", h.createOwnershipTransfer)
	authed.GET("/service-accounts/transfers", h.listOwnershipTransfers)
	authed.POST("/service-accounts/transfers/:id/accept", h.acceptOwnershipTransfer)
	authed.POST("/service-accounts/transfers/:id/decline", h.declineOwnershipTransfer)
	authed.POST("/documents", h.createDocument)
	authed.GET("/documents", h.listDocuments)
	authed.GET("/access-requests", h.listManagedAccessRequests)
	authed.POST("/documents/:id/access-requests", activityLimit, h.requestDocumentAccess)
	authed.GET("/documents/:id/access-requests", h.listDocumentAccessRequests)
	authed.DELETE("/documents/:id/access-requests/:requester_type/:requester_id", h.declineDocumentAccessRequest)
	authed.GET("/documents/:id/access", h.documentAccess)
	authed.PATCH("/documents/:id", h.patchDocument)
	authed.DELETE("/documents/:id", h.deleteDocument)
	authed.POST("/documents/:id/grants", h.createGrant)
	authed.PATCH("/documents/:id/grants/:grant_id", h.patchGrant)
	authed.DELETE("/documents/:id/grants/:grant_id", h.deleteGrant)
	authed.POST("/documents/:id/approvers", h.createApprover)
	authed.GET("/documents/:id/approvers", h.listApprovers)
	authed.DELETE("/documents/:id/approvers/:approver_id", h.deleteApprover)
	authed.POST("/documents/:id/approvals", decisionLimit, h.createApproval)
	authed.GET("/documents/:id/approvals", h.listApprovals)
	authed.DELETE("/documents/:id/approvals/:approval_id", h.deleteApproval)
	authed.POST("/documents/:id/versions", h.createVersion)
	authed.POST("/documents/:id/edits", h.editDocument)
	authed.POST("/documents/:id/ops", opsLimit, h.appendOperation)
	authed.POST("/documents/:id/versions/:version_id/restore", h.restoreVersion)
	authed.GET("/documents/:id/labels", h.listDocumentLabels)
	authed.PUT("/documents/:id/labels", h.replaceDocumentLabels)
	authed.POST("/documents/:id/github/raw", h.githubRawContent)
	authed.POST("/documents/:id/comments", h.createComment)
	authed.GET("/me/notifications", activityLimit, h.notificationPreferences)
	authed.PUT("/me/notifications", activityLimit, h.setNotificationPreferences)
	authed.GET("/documents/:id/notifications", activityLimit, h.documentNotificationPreferences)
	authed.GET("/documents/:id/headings", activityLimit, h.documentHeadings)
	authed.GET("/documents/:id/link", activityLimit, h.documentLink)
	authed.PUT("/documents/:id/notifications", activityLimit, h.setDocumentNotificationPreferences)
	authed.POST("/documents/:id/presence", presenceLimit.handle, h.postDocumentPresence)
	authed.POST("/documents/:id/cursor", cursorLimit.handle, h.postDocumentCursor)
	authed.PATCH("/documents/:id/kv", h.patchDocumentKV)
	authed.POST("/documents/:id/comments/:comment_id/replies", h.createCommentReply)
	authed.PATCH("/documents/:id/comments/:comment_id", commentLimit, h.patchComment)
	authed.DELETE("/documents/:id/comments/:comment_id", h.deleteComment)
	authed.PUT("/documents/:id/comments/:comment_id/reactions/:emoji", h.putCommentReaction)
	authed.DELETE("/documents/:id/comments/:comment_id/reactions/:emoji", h.deleteCommentReaction)
	authed.PUT("/documents/:id/comments/:comment_id/read", h.markCommentThreadRead)
	authed.GET("/documents/:id/highlights", h.listHighlights)
	authed.POST("/documents/:id/highlights", highlightLimit, h.createHighlight)
	authed.PATCH("/documents/:id/highlights/:highlight_id", highlightLimit, h.patchHighlight)
	authed.DELETE("/documents/:id/highlights/:highlight_id", highlightLimit, h.deleteHighlight)
	authed.POST("/folders", h.createFolder)
	authed.GET("/folders", h.listFolders)
	authed.GET("/folders/:id", h.getFolder)
	authed.PATCH("/folders/:id", accessLimit, h.patchFolder)
	authed.DELETE("/folders/:id", accessLimit, h.deleteFolder)
	authed.GET("/folders/:id/access", h.folderAccess)
	authed.POST("/folders/:id/grants", accessLimit, h.createFolderGrant)
	authed.PATCH("/folders/:id/grants/:grant_id", accessLimit, h.patchFolderGrant)
	authed.DELETE("/folders/:id/grants/:grant_id", accessLimit, h.deleteFolderGrant)
	authed.GET("/folders/:id/documents", h.listFolderDocs)
	authed.POST("/folders/:id/documents", accessLimit, h.moveDocToFolder)
	authed.DELETE("/folders/:id/documents/:doc_id", accessLimit, h.moveDocToRoot)
	authed.GET("/pins", h.listPins)
	authed.PUT("/pins/:resource_type/:resource_id", h.putPin)
	authed.DELETE("/pins/:resource_type/:resource_id", h.deletePin)
	authed.GET("/featured", h.listFeatured)
	authed.DELETE("/featured/:id", h.hideFeatured)
	authed.GET("/integrations/github", h.githubStatus)
	authed.GET("/integrations/github/start", h.githubOAuthStart)
	authed.GET("/integrations/github/callback", h.githubOAuthCallback)
	authed.DELETE("/integrations/github", h.githubDisconnect)
}

type handlers struct{ deps dependencies }

const principalContextKey = "principal"

func (h handlers) needDocRole(c *gin.Context, docID string, need repo.Role) bool {
	_, ok := h.docRole(c, docID, need)
	return ok
}

// docRole returns the role of the caller on a document when it is need or
// more. Otherwise it answers the caller as needDocRole does.
func (h handlers) docRole(c *gin.Context, docID string, need repo.Role) (repo.Role, bool) {
	role, err := h.deps.repository.RoleForDocument(c.Request.Context(), *current(c), docID)
	if err != nil {
		// A lookup failure is a server fault, not a permission verdict.
		internalErr(c, err)
		return role, false
	}
	if atLeast(role, need) {
		return role, true
	}
	// RoleNone also means that the document does not exist. Then the answer
	// is 404, which GET /v1/documents/{id} already gives to every caller.
	switch _, err := h.deps.repository.GetDocument(c.Request.Context(), docID); {
	case errors.Is(err, repo.ErrNotFound):
		notFound(c)
	case err != nil:
		internalErr(c, err)
	default:
		denyDocRole(c, need)
	}
	return role, false
}

// denyDocRole answers a caller whose role on a document is less than need.
func denyDocRole(c *gin.Context, need repo.Role) {
	switch p := current(c); {
	case p.Type == auth.PrincipalAnonymous:
		// After sign-in, the reader can have a role that anyone does not have.
		unauthorized(c)
	case groupMembershipUnavailable(p):
		groupMembershipUnavailableResponse(c)
	default:
		forbidden(c, string(need)+" role required")
	}
}

// readerAuthenticator authenticates the routes that read a document. On a
// public deployment, a caller without credentials reads as anonymous.
func (d dependencies) readerAuthenticator() auth.Authenticator {
	if d.deployment == DeploymentOrg {
		return d.authenticator
	}
	return anonymousReader{d.authenticator}
}

// anonymousReader gives the anonymous principal to a caller without
// credentials. An invalid bearer token still fails, so that a CLI or an
// agent does not mistake an expired token for a smaller audience.
type anonymousReader struct{ auth.Authenticator }

func (a anonymousReader) Authenticate(r *http.Request) (*auth.Principal, error) {
	p, err := a.Authenticator.Authenticate(r)
	if errors.Is(err, auth.ErrUnauthorized) && auth.BearerFromHeader(r.Header.Get("Authorization")) == "" {
		return &auth.Principal{Type: auth.PrincipalAnonymous}, nil
	}
	return p, err
}

// unauthorized asks the caller to sign in. A browser that opens the URL goes
// to the login page and then comes back.
func unauthorized(c *gin.Context) {
	if wantsBrowserLogin(c) {
		redirect := c.Request.URL.RequestURI()
		if !safeWebRedirect(redirect) {
			redirect = "/"
		}
		c.Abort()
		c.Redirect(http.StatusFound, "/v1/auth/google/start?mode=web&redirect="+url.QueryEscape(redirect))
		return
	}
	c.AbortWithStatusJSON(http.StatusUnauthorized, errorResponse("unauthorized", "authentication required", nil))
}

func requireAuth(a auth.Authenticator, appOrigin string, groups *googlegroups.Resolver) gin.HandlerFunc {
	return func(c *gin.Context) {
		p, err := a.Authenticate(c.Request)
		if err != nil {
			incAuth("request", "failure")
			// A credential that could not be examined, as when the database
			// is down, is not a refusal: a 401 would sign the person out.
			if !errors.Is(err, auth.ErrUnauthorized) {
				c.Abort()
				internalErr(c, err)
				return
			}
			unauthorized(c)
			return
		}
		if !allowCookieUnsafeRequest(c, appOrigin) {
			incAuth("request", "failure")
			c.Abort()
			forbidden(c, "csrf check failed")
			return
		}
		if groups != nil {
			p = groups.Resolve(c.Request.Context(), p)
		}
		incAuth("request", "success")
		c.Set(principalContextKey, p)
		c.Next()
	}
}

func groupMembershipUnavailable(p *auth.Principal) bool {
	return p != nil && p.Type == auth.PrincipalUser && p.GoogleGroupMembershipState == auth.GoogleGroupMembershipUnavailable
}

func groupMembershipUnavailableResponse(c *gin.Context) {
	incGoogleGroupAuthorizationFailure()
	c.JSON(http.StatusServiceUnavailable, errorResponse(
		"group_membership_unavailable",
		"Google Group membership could not be refreshed; try again shortly",
		nil,
	))
}

func requireResolvedGroupsForAggregate(c *gin.Context) bool {
	if groupMembershipUnavailable(current(c)) {
		groupMembershipUnavailableResponse(c)
		return false
	}
	return true
}

func allowCookieUnsafeRequest(c *gin.Context, appOrigin string) bool {
	switch c.Request.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return true
	}
	if auth.BearerFromHeader(c.GetHeader("Authorization")) != "" {
		return true
	}
	if _, err := c.Request.Cookie(auth.SessionCookieName(auth.SecureOrigin(appOrigin))); err != nil {
		return true
	}
	if appOrigin == "" {
		return true
	}
	if origin := c.GetHeader("Origin"); origin != "" {
		return sameHTTPOrigin(origin, appOrigin)
	}
	if referer := c.GetHeader("Referer"); referer != "" {
		return sameHTTPOrigin(referer, appOrigin)
	}
	return false
}

func wantsBrowserLogin(c *gin.Context) bool {
	if c.Request.Method != http.MethodGet {
		return false
	}
	accept := c.GetHeader("Accept")
	return strings.Contains(accept, "text/html") && !strings.Contains(accept, "application/json")
}

func current(c *gin.Context) *auth.Principal {
	p, ok := c.Get(principalContextKey)
	if !ok {
		return nil
	}
	principal, _ := p.(*auth.Principal)
	return principal
}

var errPayloadTooLarge = errors.New("payload too large")

const maxHTMLBytes = repo.MaxHTMLBytes

func readMultipartFile(c *gin.Context, field string) ([]byte, error) {
	f, err := c.FormFile(field)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) || errors.Is(err, multipart.ErrMessageTooLarge) {
			return nil, errPayloadTooLarge
		}
		return nil, err
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = rc.Close()
	}()
	b, err := io.ReadAll(io.LimitReader(rc, maxHTMLBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxHTMLBytes {
		return nil, errPayloadTooLarge
	}
	return b, nil
}
