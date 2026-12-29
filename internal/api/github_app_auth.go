package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/livereview/internal/aidefault"
	"github.com/livereview/internal/api/auth"
	"github.com/livereview/internal/auditlog"
	"github.com/livereview/internal/githubapp"
	"github.com/livereview/internal/license"
	"github.com/livereview/internal/notify"
	githubprovider "github.com/livereview/internal/provider_input/github"
	"github.com/livereview/network/hexmos"
	networkgithub "github.com/livereview/network/providers/github"
	storageaiconnectors "github.com/livereview/storage/aiconnectors"
	storagelicense "github.com/livereview/storage/license"
	storagegithub "github.com/livereview/storage/providers/github"
	"github.com/livereview/storage/providers/pullrequests"
	storageusers "github.com/livereview/storage/users"
)

// "Continue with GitHub" for LiveReview Cloud: one GitHub screen installs the LiveReview GitHub App and signs
// the user in. Routes only exist when the App is configured (GITHUB_APP_ID and friends); see internal/githubapp.

// registerGitHubAppRoutes wires the GitHub App endpoints. It is only called when s.githubApp is set.
func (s *Server) registerGitHubAppRoutes(public, v1 *echo.Group, authMiddleware *auth.AuthMiddleware) {
	public.GET("/auth/github-app/start", s.GitHubAppStart)
	public.GET("/auth/github-app/callback", s.GitHubAppCallback)
	v1.POST("/github-app/webhook", s.gitHubAppWebhookHandler(authMiddleware))
	v1.GET("/github-app/demo", s.GitHubAppDemo,
		authMiddleware.RequireAuth(),
		authMiddleware.BuildOrgContextFromHeader(),
		authMiddleware.ValidateOrgAccess(),
		authMiddleware.BuildPermissionContext(),
	)
	v1.GET("/github-app/install-check", s.GitHubAppInstallCheck,
		authMiddleware.RequireAuth(),
		authMiddleware.BuildOrgContextFromHeader(),
		authMiddleware.ValidateOrgAccess(),
		authMiddleware.BuildPermissionContext(),
	)
	// Session-only (RequireAuth, not API keys): it cuts a connection, so org owners only. ?uninstall=true also
	// uninstalls the App from GitHub, for every org using it.
	v1.DELETE("/github-app/installations/:connector_id", s.GitHubAppDisconnect,
		authMiddleware.RequireAuth(),
		authMiddleware.BuildOrgContextFromHeader(),
		authMiddleware.ValidateOrgAccess(),
		authMiddleware.BuildPermissionContext(),
	)
	// Session-only, any member of the org: it adds a GitHub account's repositories to the org.
	s.audited(v1, echo.POST, "/github-app/installations/:connector_id/connect",
		auditlog.Spec{Action: auditlog.ActionConnectorConnect, ResourceIDParam: "connector_id"},
		s.GitHubAppConnect,
		authMiddleware.RequireAuth(),
		authMiddleware.BuildOrgContextFromHeader(),
		authMiddleware.ValidateOrgAccess(),
		authMiddleware.BuildPermissionContext(),
	)
	// Session-only, any member of the org: starts a GitHub round trip that connects to this org and keeps the session.
	s.audited(v1, echo.POST, "/github-app/start",
		auditlog.Spec{Action: auditlog.ActionGitHubAppConnectStart},
		s.GitHubAppConnectStart,
		authMiddleware.RequireAuth(),
		authMiddleware.BuildOrgContextFromHeader(),
		authMiddleware.ValidateOrgAccess(),
		authMiddleware.BuildPermissionContext(),
	)
}

type githubAppInstallCheckResponse struct {
	// Applicable is false when the input is not a pull request (or repository) on the App's GitHub host.
	Applicable bool `json:"applicable"`
	// Installed is true when one of the org's GitHub connectors already lists the repository.
	Installed  bool   `json:"installed"`
	Owner      string `json:"owner,omitempty"`
	Repository string `json:"repository,omitempty"`
	// TargetID is the owner's numeric GitHub id, used to open GitHub's install page already on that owner.
	TargetID int64 `json:"target_id,omitempty"`
}

// githubAppOwnerRepo reads "owner/repo" from ?repo=, or from a GitHub pull request URL in ?url= on the App's own
// GitHub host. ok is false for anything else.
func (s *Server) githubAppOwnerRepo(c echo.Context) (owner, repo string, ok bool) {
	full := strings.Trim(strings.TrimSpace(c.QueryParam("repo")), "/")
	if full == "" {
		raw := strings.TrimSpace(c.QueryParam("url"))
		u, err := url.Parse(raw)
		base, baseErr := url.Parse(s.githubApp.BaseURL)
		if err != nil || baseErr != nil || !strings.EqualFold(u.Hostname(), base.Hostname()) {
			return "", "", false
		}
		full = githubPullRepo(raw)
	}
	parts := strings.Split(full, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// GitHubAppInstallCheck tells the UI whether LiveReview can already post to a repository for the caller's org, and
// if not, which GitHub account the app should be installed on (so the install page can open on it). It only reads
// the org's own connectors (tenant-scoped) plus one public GitHub lookup of the owner's id.
func (s *Server) GitHubAppInstallCheck(c echo.Context) error {
	orgID, ok := auth.GetOrgIDFromContext(c)
	if !ok {
		return c.JSON(http.StatusUnauthorized, map[string]string{"error": "Org context not found"})
	}
	owner, repo, ok := s.githubAppOwnerRepo(c)
	if !ok {
		return c.JSON(http.StatusOK, githubAppInstallCheckResponse{})
	}
	resp := githubAppInstallCheckResponse{Applicable: true, Owner: owner, Repository: owner + "/" + repo}

	store := storagegithub.NewTokenStore(s.db)
	_, err := store.FindPreferredConnectorForRepo(orgID, resp.Repository)
	switch {
	case err == nil:
		resp.Installed = true
		return c.JSON(http.StatusOK, resp)
	case !errors.Is(err, sql.ErrNoRows):
		log.Printf("[GitHubApp] install-check: connector lookup failed for %s (org %d): %v", resp.Repository, orgID, err)
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to check the GitHub connection"})
	}
	// Right after an install the repositories are not synced yet, but an all-repositories install already covers it.
	if all, err := store.HasAppConnectorForOwnerAllRepos(orgID, owner); err != nil {
		log.Printf("[GitHubApp] install-check: owner lookup failed for %s (org %d): %v", owner, orgID, err)
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to check the GitHub connection"})
	} else if all {
		resp.Installed = true
		return c.JSON(http.StatusOK, resp)
	}

	// Not installed: look up the owner's id so GitHub can open the install page on that account. A failed lookup
	// only costs the shortcut; the install page then lists the accounts as before.
	cfg := s.githubApp
	ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
	defer cancel()
	appJWT, err := networkgithub.MintAppJWT(cfg.AppID, cfg.PrivateKey, time.Now())
	if err == nil {
		var user *networkgithub.PublicUser
		if user, err = networkgithub.GetUserByLogin(ctx, cfg.APIBaseURL(), appJWT, owner); err == nil {
			resp.TargetID = user.ID
		}
	}
	if err != nil {
		log.Printf("[GitHubApp] install-check: could not resolve GitHub owner %q: %v", owner, err)
	}
	return c.JSON(http.StatusOK, resp)
}

// GitHubAppDisconnect stops the caller's org using a GitHub App installation. Several orgs can share one
// installation, so there are two ways:
//   - default: only this org's connector is marked removed (its cached token cleared, its repositories dropped);
//     the App stays installed on GitHub and other orgs keep working. Plain GitHub sign-ins don't reconnect it;
//     Connect (GitHubAppConnect), or installing or configuring the App again, does.
//   - ?uninstall=true: also uninstalls the App from the GitHub account or organization (as the App, via its own
//     JWT), which ends it for every org using it, so every org's connector is removed here too (GitHub's
//     "installation deleted" webhook, which follows, then finds nothing left to do).
func (s *Server) GitHubAppDisconnect(c echo.Context) error {
	orgID, ok := auth.GetOrgIDFromContext(c)
	if !ok {
		return c.JSON(http.StatusUnauthorized, map[string]string{"error": "Org context not found"})
	}
	if pc := auth.GetPermissionContext(c); pc == nil || pc.RequireOrgOwner() != nil {
		return c.JSON(http.StatusForbidden, map[string]string{"error": "Only an organization owner can disconnect a GitHub installation"})
	}
	connectorID, err := strconv.ParseInt(c.Param("connector_id"), 10, 64)
	if err != nil || connectorID <= 0 {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid connector id"})
	}
	uninstall := c.QueryParam("uninstall") == "true"
	store := storagegithub.NewTokenStore(s.db)
	rec, err := store.GetGitHubTokenByConnectorID(connectorID)
	// Same answer for "does not exist", "not a GitHub App connector" and "another org's": never confirm other orgs' ids.
	if err != nil || rec == nil || rec.OrgID != orgID || rec.TokenType != storagegithub.TokenTypeGitHubApp {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "GitHub installation not found"})
	}
	var meta struct {
		InstallationID int64 `json:"installation_id"`
	}
	if err := json.Unmarshal(rec.Metadata, &meta); err != nil || meta.InstallationID <= 0 {
		log.Printf("[GitHubApp] disconnect connector %d: no installation id in metadata", connectorID)
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to disconnect"})
	}
	repos := pullrequests.NewStore(s.db)

	if !uninstall {
		if err := store.DisconnectAppConnector(connectorID); err != nil {
			log.Printf("[GitHubApp] disconnect connector %d (org %d) failed: %v", connectorID, orgID, err)
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to disconnect"})
		}
		if err := repos.DeleteRepositoriesByConnector(connectorID); err != nil {
			log.Printf("[GitHubApp] disconnect connector %d: dropping repositories failed: %v", connectorID, err)
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to disconnect"})
		}
		return c.JSON(http.StatusOK, map[string]string{"status": "disconnected"})
	}

	// Uninstall from GitHub first: if that fails nothing has changed and the owner can simply retry.
	cfg := s.githubApp
	ctx, cancel := context.WithTimeout(c.Request().Context(), 20*time.Second)
	defer cancel()
	appJWT, err := networkgithub.MintAppJWT(cfg.AppID, cfg.PrivateKey, time.Now())
	if err == nil {
		err = networkgithub.DeleteInstallation(ctx, cfg.APIBaseURL(), appJWT, meta.InstallationID)
	}
	if err != nil {
		log.Printf("[GitHubApp] disconnect connector %d (org %d): uninstalling installation %d failed: %v", connectorID, orgID, meta.InstallationID, err)
		return c.JSON(http.StatusBadGateway, map[string]string{"error": "Could not uninstall the app from GitHub. Please try again."})
	}
	recs, err := store.ListAppConnectorsByInstallation(cfg.BaseURL, meta.InstallationID)
	if err != nil {
		log.Printf("[GitHubApp] uninstall installation %d: listing its connectors failed: %v", meta.InstallationID, err)
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to disconnect"})
	}
	// Remove every org's connector even if one fails. Retrying is safe: GitHub answers 404 for the already
	// uninstalled App, which DeleteInstallation treats as done.
	yes, failed := true, false
	for _, r := range recs {
		err := store.SetAppConnectorFlags(r.ID, &yes, nil)
		if err == nil {
			err = repos.DeleteRepositoriesByConnector(r.ID)
		}
		if err != nil {
			log.Printf("[GitHubApp] uninstall installation %d: removing connector %d failed: %v", meta.InstallationID, r.ID, err)
			failed = true
		}
	}
	if failed {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to disconnect"})
	}
	return c.JSON(http.StatusOK, map[string]string{"status": "uninstalled"})
}

// GitHubAppConnect connects an installation the caller's org has available but not connected: one it disconnected,
// or one it was offered at sign-in because another LiveReview org already uses it. It keeps the repository scope
// worked out at the org's last GitHub sign-in (every repository, or only those its GitHub user can access), so it
// needs no trip to GitHub; minting a token proves the App is still installed. Any member of the org may connect
// (the route's middleware checks membership); disconnecting stays owner-only.
func (s *Server) GitHubAppConnect(c echo.Context) error {
	orgID, ok := auth.GetOrgIDFromContext(c)
	if !ok {
		return c.JSON(http.StatusUnauthorized, map[string]string{"error": "Org context not found"})
	}
	connectorID, err := strconv.ParseInt(c.Param("connector_id"), 10, 64)
	if err != nil || connectorID <= 0 {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid connector id"})
	}
	store := storagegithub.NewTokenStore(s.db)
	rec, err := store.GetGitHubTokenByConnectorID(connectorID)
	// Same answer for "does not exist", "not a GitHub App connector" and "another org's": never confirm other orgs' ids.
	if err != nil || rec == nil || rec.OrgID != orgID || rec.TokenType != storagegithub.TokenTypeGitHubApp {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "GitHub installation not found"})
	}
	var meta struct {
		InstallationID int64  `json:"installation_id"`
		AccountLogin   string `json:"account_login"`
		Removed        bool   `json:"removed"`
		Disconnected   bool   `json:"disconnected"`
		Suspended      bool   `json:"suspended"`
	}
	if err := json.Unmarshal(rec.Metadata, &meta); err != nil || meta.InstallationID <= 0 {
		log.Printf("[GitHubApp] connect connector %d: no installation id in metadata", connectorID)
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to connect"})
	}
	switch {
	case !meta.Removed:
		return c.JSON(http.StatusConflict, map[string]string{"error": "This GitHub account is already connected"})
	case !meta.Disconnected:
		return c.JSON(http.StatusConflict, map[string]string{"error": "The app is no longer installed on " + meta.AccountLogin + ". Install it again to connect it."})
	case meta.Suspended:
		return c.JSON(http.StatusConflict, map[string]string{"error": "The app is suspended on " + meta.AccountLogin + " on GitHub. Unsuspend it there first."})
	}

	cfg := s.githubApp
	ctx, cancel := context.WithTimeout(c.Request().Context(), 20*time.Second)
	defer cancel()
	appJWT, err := networkgithub.MintAppJWT(cfg.AppID, cfg.PrivateKey, time.Now())
	if err != nil {
		log.Printf("[GitHubApp] connect connector %d: minting the app JWT failed: %v", connectorID, err)
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to connect"})
	}
	tok, err := networkgithub.CreateInstallationToken(ctx, cfg.APIBaseURL(), appJWT, meta.InstallationID)
	if err != nil {
		var apiErr *networkgithub.APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
			// Uninstalled while we missed the webhook: record it, so it stops being offered.
			yes := true
			if flagErr := store.SetAppConnectorFlags(connectorID, &yes, nil); flagErr != nil {
				log.Printf("[GitHubApp] connect connector %d: marking it removed failed: %v", connectorID, flagErr)
			}
			return c.JSON(http.StatusConflict, map[string]string{"error": "The app is no longer installed on " + meta.AccountLogin + ". Install it again to connect it."})
		}
		log.Printf("[GitHubApp] connect connector %d: minting an installation token failed: %v", connectorID, err)
		return c.JSON(http.StatusBadGateway, map[string]string{"error": "Could not reach GitHub. Please try again."})
	}
	if err := store.ConnectAppConnector(connectorID, tok.Token, tok.ExpiresAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// Connected (or uninstalled) by someone else in the meantime.
			return c.JSON(http.StatusConflict, map[string]string{"error": "This GitHub account changed in the meantime. Refresh the page."})
		}
		log.Printf("[GitHubApp] connect connector %d (org %d) failed: %v", connectorID, orgID, err)
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to connect"})
	}
	s.syncGitHubAppConnectorAsync(connectorID, true)
	s.notifyFirstGitHubConnect(orgID)
	return c.JSON(http.StatusOK, map[string]string{"status": "connected"})
}

// notifyFirstGitHubConnect pings Discord the first time an org connects
// GitHub, and never again. Runs entirely off the request path: the atomic
// claim (notify.ClaimFirstGitHubConnect) and the webhook POST both happen in
// the goroutine, so this adds no latency to GitHubAppConnect.
func (s *Server) notifyFirstGitHubConnect(orgID int64) {
	go func() {
		claimed, err := notify.ClaimFirstGitHubConnect(context.Background(), s.db, orgID)
		if err != nil {
			log.Printf("[discord-notify] claim first github connect for org %d failed: %v", orgID, err)
			return
		}
		if !claimed {
			return
		}
		var orgName string
		if err := s.db.QueryRow(`SELECT name FROM orgs WHERE id = $1`, orgID).Scan(&orgName); err != nil {
			orgName = fmt.Sprintf("org_id=%d", orgID)
		}
		notify.PostMilestone(fmt.Sprintf("🔗 **First GitHub connect** — %s", orgName))
	}()
}

// ---------------------------------------------------------------------------------------------------------
// start

// GitHubAppStart begins the /gh-login round trip ("Continue with GitHub"): a signed state (mirrored in a cookie) then
// a redirect to the OAuth authorize page. It always signs in as the GitHub user's email, so it never installs:
// installing from inside the app goes through GitHubAppConnectStart, which keeps the user's session.
func (s *Server) GitHubAppStart(c echo.Context) error {
	return s.redirectToGitHub(c, sanitizeGHSrc(c.QueryParam("src")), ghModeSignin, 0, true)
}

// redirectToGitHub sends an unbound (/gh-login) round trip to GitHub.
func (s *Server) redirectToGitHub(c echo.Context, src, mode string, targetID int64, getStarted bool) error {
	target, err := s.githubAppStartURL(c, ghState{Src: src, Mode: mode, GetStarted: getStarted}, targetID)
	if err != nil {
		return s.githubAppErrorPage(c, http.StatusInternalServerError, "Could not start sign-in. Please try again.")
	}
	return c.Redirect(http.StatusFound, target)
}

// githubAppStartURL signs st (adding the nonce and expiry), mirrors the nonce in the state cookie and returns the
// GitHub page to send the browser to: the install page (on targetID when set), or the authorize page in sign-in mode.
func (s *Server) githubAppStartURL(c echo.Context, st ghState, targetID int64) (string, error) {
	nonce, err := newGHNonce()
	if err != nil {
		return "", err
	}
	st.Nonce, st.Exp = nonce, time.Now().Add(ghStateTTL).Unix()
	signed, err := signGHState(st, s.githubAppSecret)
	if err != nil {
		return "", err
	}

	// Lax, not Strict: the return trip from GitHub is a cross-site top-level GET, which Strict would drop.
	// nosemgrep: go.lang.security.audit.net.cookie-missing-secure.cookie-missing-secure -- Secure is set whenever the request is HTTPS (plain HTTP only happens in local development)
	c.SetCookie(&http.Cookie{
		Name: ghStateCookieName, Value: nonce, Path: "/api/v1/auth/github-app",
		MaxAge: int(ghStateTTL.Seconds()), HttpOnly: true, Secure: c.Scheme() == "https", SameSite: http.SameSiteLaxMode,
	})

	switch {
	case st.Mode == ghModeSignin:
		return s.githubApp.AuthorizeURL(signed), nil
	case targetID > 0:
		return s.githubApp.InstallURLForTarget(signed, targetID), nil
	default:
		return s.githubApp.InstallURL(signed), nil
	}
}

type githubAppConnectStartRequest struct {
	// "install" (default): GitHub's install page, to install the App or pick repositories. "discover": GitHub's
	// authorize page, which connects or offers every account the GitHub user can already see the App on.
	Mode string `json:"mode"`
	Src  string `json:"src"`
	// TargetID (install only) is the numeric GitHub id of the account or organization to install on, so GitHub opens
	// straight at it instead of listing them; anything that is not a positive number is ignored.
	TargetID int64 `json:"target_id"`
	// Return is the page to come back to: "git" (default), "get-started" or "review/<id>".
	Return string `json:"return"`
	// NewTab: when true, the callback shows a "close this tab" page for already-connected users instead of redirecting.
	NewTab bool `json:"new_tab"`
}

// GitHubAppConnectStart begins a GitHub round trip for the signed-in user's current org and returns the GitHub URL
// to open (a navigation can't carry the session token, so the UI asks for the URL first). The state names the org
// and user, so the callback connects there and leaves the session alone: the GitHub account only proves which
// installations it can access, whatever its email.
func (s *Server) GitHubAppConnectStart(c echo.Context) error {
	orgID, ok := auth.GetOrgIDFromContext(c)
	user := auth.GetUser(c)
	if !ok || user == nil {
		return c.JSON(http.StatusUnauthorized, map[string]string{"error": "Org context not found"})
	}
	var req githubAppConnectStartRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
	}
	mode, targetID := ghModeInstall, req.TargetID
	switch req.Mode {
	case "", ghModeInstall:
	case "discover":
		mode, targetID = ghModeSignin, 0
	default:
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "mode must be install or discover"})
	}
	if targetID < 0 {
		targetID = 0
	}
	target, err := s.githubAppStartURL(c, ghState{
		Src: sanitizeGHSrc(req.Src), Mode: mode, OrgID: orgID, UserID: user.ID, Return: sanitizeGHReturn(req.Return), NewTab: req.NewTab,
	}, targetID)
	if err != nil {
		log.Printf("[GitHubApp] connect start (org %d): %v", orgID, err)
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "Could not start connecting to GitHub. Please try again."})
	}
	return c.JSON(http.StatusOK, map[string]string{"url": target})
}

// ---------------------------------------------------------------------------------------------------------
// callback

func pickPrimaryVerifiedEmail(emails []networkgithub.UserEmail) string {
	for _, e := range emails {
		if e.Primary && e.Verified && strings.Contains(e.Email, "@") {
			return strings.ToLower(strings.TrimSpace(e.Email))
		}
	}
	return ""
}

// GitHubAppCallback finishes the round trip: verify the state, prove who the GitHub user is and which installations
// they can access, then either connect them to the signed-in org that started the trip (bound: see
// finishBoundGitHubAppCallback), or sign the GitHub user in through Hexmos (cloud), connect the installation to
// their org, and hand the browser to the normal Cloud login with the Hexmos JWT (/gh-login).
func (s *Server) GitHubAppCallback(c echo.Context) error {
	cfg := s.githubApp
	ctx := c.Request().Context()

	if c.QueryParam("setup_action") == "request" {
		// A member asked an owner to approve the install; there is no installation (and no code) yet. The state is
		// only read to pick the page to go back to; nothing is connected here.
		if st, err := verifyGHState(c.QueryParam("state"), s.githubAppSecret, time.Now()); err == nil && st.OrgID != 0 {
			return s.githubAppBoundErrorPage(c, st, http.StatusOK, "Installation requested. An owner of the GitHub organization needs to approve it on GitHub; you'll get an email when they do. Then come back here and choose Find my GitHub accounts.")
		}
		return s.githubAppErrorPage(c, http.StatusOK, "Installation requested. An owner of the GitHub organization needs to approve it on GitHub; you'll get an email when they do. Then start again from the sign-in page.")
	}

	// 1. state: signed, unexpired, and bound to this browser by the cookie nonce.
	state, err := verifyGHState(c.QueryParam("state"), s.githubAppSecret, time.Now())
	cookie, cookieErr := c.Cookie(ghStateCookieName)
	// nosemgrep: go.lang.security.audit.net.cookie-missing-secure.cookie-missing-secure -- expiring cookie; Secure matches how it was set (HTTPS only outside local development)
	c.SetCookie(&http.Cookie{Name: ghStateCookieName, Value: "", Path: "/api/v1/auth/github-app", MaxAge: -1, HttpOnly: true, Secure: c.Scheme() == "https", SameSite: http.SameSiteLaxMode})
	if err != nil || cookieErr != nil || !hmac.Equal([]byte(cookie.Value), []byte(state.Nonce)) {
		return s.githubAppErrorPage(c, http.StatusBadRequest, "This sign-in link expired or was opened in a different browser. Please start again.")
	}
	// From here on a bound round trip's errors link back to the app page it started on.
	fail := func(status int, message string) error {
		if state.OrgID != 0 {
			return s.githubAppBoundErrorPage(c, state, status, message)
		}
		return s.githubAppErrorPage(c, status, message)
	}

	code := c.QueryParam("code")
	if code == "" {
		return fail(http.StatusBadRequest, "GitHub did not return an authorization code. Please start again.")
	}

	// 2. the GitHub user.
	userTok, err := networkgithub.ExchangeUserCode(ctx, cfg.BaseURL, cfg.ClientID, cfg.ClientSecret, code)
	if err != nil {
		log.Printf("[GitHubApp] code exchange failed: %v", err)
		return fail(http.StatusBadRequest, "GitHub rejected the sign-in code. Please start again.")
	}
	userToken := userTok.AccessToken

	// 3. the installation must belong to this GitHub user; otherwise anyone could claim someone else's by editing the URL.
	installs, err := networkgithub.ListUserInstallations(ctx, cfg.APIBaseURL(), userToken)
	if err != nil {
		log.Printf("[GitHubApp] list installations failed: %v", err)
		return fail(http.StatusBadGateway, "Could not read your GitHub installations. Please try again.")
	}
	var targets []networkgithub.Installation
	explicit := c.QueryParam("installation_id") != ""
	for _, inst := range installs {
		if inst.AppID != cfg.AppID || inst.Suspended {
			continue
		}
		if explicit && strconv.FormatInt(inst.ID, 10) != c.QueryParam("installation_id") {
			continue
		}
		targets = append(targets, inst)
	}
	if explicit && len(targets) == 0 {
		return fail(http.StatusForbidden, "That installation doesn't belong to your GitHub account.")
	}
	if state.OrgID != 0 {
		return s.finishBoundGitHubAppCallback(c, state, targets, explicit, userToken)
	}

	// The rest signs in as the GitHub user (/gh-login), so it needs their verified email.
	emails, err := networkgithub.ListUserEmails(ctx, cfg.APIBaseURL(), userToken)
	if err != nil {
		log.Printf("[GitHubApp] list emails failed: %v", err)
		return s.githubAppErrorPage(c, http.StatusBadGateway, "Could not read your GitHub email address. Please try again.")
	}
	email := pickPrimaryVerifiedEmail(emails)
	if email == "" {
		return s.githubAppErrorPage(c, http.StatusBadRequest, "Your GitHub account needs a verified primary email address to sign in.")
	}

	// Signing in with GitHub (no installation_id) is allowed with nothing installed yet: the account is created
	// below, then the user is sent straight on to GitHub's install page (no LiveReview session yet, so there is no
	// login screen flash in between). The callback that follows the install signs them in.
	if len(targets) == 0 && state.Mode != ghModeSignin {
		return s.githubAppErrorPage(c, http.StatusBadRequest, "The LiveReview GitHub App isn't installed on your account yet. Please start again and choose Install.")
	}

	// 4. identity: a Hexmos account (Parse user + JWT) and its LiveReview user + org.
	if !s.deploymentConfig.IsCloud {
		return s.githubAppErrorPage(c, http.StatusNotImplemented, "Sign-in with GitHub is only available on LiveReview Cloud for now.")
	}
	signup, err := hexmos.ExternalProviderSignup(ctx, "github_app", userToken, "livereview")
	if err != nil {
		log.Printf("[GitHubApp] fw-parse signup failed: %v", err)
		return s.githubAppErrorPage(c, http.StatusBadGateway, "Could not create your Hexmos account right now. Please try again in a moment.")
	}
	if !strings.EqualFold(signup.User.Email, email) {
		log.Printf("[GitHubApp] fw-parse email %q differs from verified GitHub email %q", signup.User.Email, email)
		return s.githubAppErrorPage(c, http.StatusBadRequest, "Your GitHub email did not match your Hexmos account. Please contact support.")
	}
	first, last := signup.User.FirstName, signup.User.LastName
	provisioned, err := s.authHandlers.EnsureCloudUserCore(auth.EnsureCloudUserInput{
		JWT: signup.JWT, Email: email, FirstName: first, LastName: last, Source: "gh-login:" + state.Src,
	})
	if err != nil {
		var cerr *auth.EnsureCloudUserError
		if errors.As(err, &cerr) && cerr.Status < http.StatusInternalServerError {
			log.Printf("[GitHubApp] ensure cloud user rejected: %v", err)
			return s.githubAppErrorPage(c, http.StatusBadRequest, "Could not set up your LiveReview account. Please contact support.")
		}
		log.Printf("[GitHubApp] ensure cloud user failed: %v", err)
		return s.githubAppErrorPage(c, http.StatusInternalServerError, "Could not set up your LiveReview account. Please try again.")
	}
	// Every /gh-login sign-in, not just the first one — launch campaigns (src) need
	// to see all traffic through this entry point, unlike the one-time signup/milestone
	// pings elsewhere. finishBoundGitHubAppCallback (in-app "connect GitHub") never
	// reaches here, so this never fires for an already-logged-in user connecting GitHub.
	kind := "returning login"
	if provisioned.CreatedUser {
		kind = "new signup"
	}
	notify.PostMilestone(fmt.Sprintf("🔑 **GH login** (%s) — `%s` (src=%s)", kind, email, state.Src))
	if provisioned.CreatedOrg {
		if err := storageusers.NewUserStore(s.db).SetOrgSignupPath(provisioned.OrgID, "gh_app"); err != nil {
			log.Printf("[GitHubApp] could not record signup_path for org %d: %v", provisioned.OrgID, err)
		}
		// Done here, before the "nothing installed yet" redirect, so it applies whichever way the flow continues.
		if state.Src == ghSrcLaunchTrial {
			s.grantLaunchTrialManagedAI(ctx, provisioned.OrgID)
		}
	}

	if len(targets) == 0 {
		return s.redirectToGitHub(c, state.Src, ghModeInstall, 0, state.GetStarted)
	}

	// 5. connect each installation to the org. Other orgs may use the same installation (each has its own
	// connector), and each gets only the repositories its GitHub user can access (see connectGitHubAppInstallation).
	// On a plain sign-in, one another org already uses is only offered: the org's owner connects it from the UI.
	connected, failed := 0, 0
	alreadyConnected := false // a connector for one of these installations existed before this sign-in
	for _, inst := range targets {
		connectorID, created, resync, err := s.connectGitHubAppInstallation(ctx, provisioned.OrgID, inst, userToken, explicit)
		if errors.Is(err, storagegithub.ErrAppConnectorDisconnected) || errors.Is(err, storagegithub.ErrAppConnectorOffered) {
			// Recorded as available, not connected: the org disconnected it on purpose, or someone in another org
			// installed it. Connect on the GitHub App page, or installing or configuring the App again, connects it.
			continue
		}
		if err != nil {
			log.Printf("[GitHubApp] connecting installation %d failed: %v", inst.ID, err)
			// The installation just approved must connect; on a plain sign-in one failing installation
			// shouldn't block the others (or the sign-in).
			if explicit {
				return s.githubAppErrorPage(c, http.StatusBadGateway, "Could not connect your GitHub installation. Please try again.")
			}
			failed++
			continue
		}
		connected++
		if !created {
			alreadyConnected = true
		}
		s.syncGitHubAppConnectorAsync(connectorID, created || resync)
	}
	if connected == 0 && failed > 0 {
		return s.githubAppErrorPage(c, http.StatusBadGateway, "Could not connect your GitHub installation. Please try again.")
	}

	// 6. hand over to the normal Cloud login, using the same ?data= contract the Hexmos onelogin uses.
	data, err := json.Marshal(map[string]interface{}{
		"result": map[string]interface{}{
			"jwt": signup.JWT,
			"data": map[string]interface{}{
				"email":         email,
				"first_name":    first,
				"last_name":     last,
				"username":      signup.User.Username,
				"profilePicUrl": signup.User.ProfilePicURL,
			},
		},
	})
	if err != nil {
		return s.githubAppErrorPage(c, http.StatusInternalServerError, "Could not finish sign-in. Please try again.")
	}
	// A user can belong to several LiveReview orgs and the UI opens whichever one it last used. Tell it which org the
	// installation(s) were connected to (read and cleared by ui/src/index.tsx); otherwise get-started asks the wrong
	// org, finds no GitHub connection and sends the user back to GitHub. Not a secret, so not HttpOnly.
	// nosemgrep: go.lang.security.audit.net.cookie-missing-secure.cookie-missing-secure, go.lang.security.audit.net.cookie-missing-httponly.cookie-missing-httponly -- the UI must read it from JS (index.tsx); holds only an org id; Secure whenever HTTPS
	c.SetCookie(&http.Cookie{
		Name: ghOrgCookieName, Value: strconv.FormatInt(provisioned.OrgID, 10), Path: "/",
		MaxAge: 300, Secure: c.Scheme() == "https", SameSite: http.SameSiteLaxMode,
	})
	// A returning user (plain GitHub sign-in, nothing new installed, their org and connection already existed) has
	// finished onboarding: send them to the GitHub App card on Git Providers, where their accounts are managed, instead of get-started.
	// Everyone else who started on /gh-login lands on get-started, including a returning user with nothing connected
	// (say, only offered an installation another LiveReview account uses): it offers Connect and then the next steps.
	next := ""
	switch {
	case state.Src == ghSrcAppSumo:
		// AppSumo buyers signed in from the redeem page; send them back there to claim (the token waits in
		// the tab's sessionStorage). No launch-trial grant: the free allowance comes with the claim.
		next = ghNextAppSumo
	case state.Mode == ghModeSignin && !explicit && alreadyConnected && !provisioned.CreatedOrg:
		next = ghNextGitProviders
	case state.GetStarted:
		next = ghNextGetStarted
	}
	if next != "" {
		// nosemgrep: go.lang.security.audit.net.cookie-missing-secure.cookie-missing-secure, go.lang.security.audit.net.cookie-missing-httponly.cookie-missing-httponly -- the UI must read it from JS (index.tsx); holds only a page hint; Secure whenever HTTPS
		c.SetCookie(&http.Cookie{
			Name: ghNextCookieName, Value: next, Path: "/",
			MaxAge: 300, Secure: c.Scheme() == "https", SameSite: http.SameSiteLaxMode,
		})
	}
	return c.Redirect(http.StatusFound, "/?data="+url.QueryEscape(string(data)))
}

// finishBoundGitHubAppCallback ends a round trip started inside the app (GitHubAppConnectStart). GitHub only proves
// which installations this GitHub user can access; the org and the user come from the signed state, so the browser
// keeps its session whatever email the GitHub account uses, and no Hexmos account, LiveReview user or org is
// created. Each installation is connected exactly as on a GitHub sign-in (see connectGitHubAppInstallation): explicit
// (just installed or configured) connects it; otherwise one another org already uses is only offered (Connect).
func (s *Server) finishBoundGitHubAppCallback(c echo.Context, state *ghState, targets []networkgithub.Installation, explicit bool, userToken string) error {
	ctx := c.Request().Context()
	fail := func(status int, message string) error { return s.githubAppBoundErrorPage(c, state, status, message) }

	// The session may have changed during the round trip (removed from the org, deactivated): check again.
	hasAccess, isSuperAdmin, err := storageusers.NewUserStore(s.db).ActiveOrgAccess(ctx, state.UserID, state.OrgID)
	if err != nil {
		log.Printf("[GitHubApp] bound callback: access check for user %d in org %d failed: %v", state.UserID, state.OrgID, err)
		return fail(http.StatusInternalServerError, "Could not check your LiveReview access. Please try again.")
	}
	if !hasAccess {
		return fail(http.StatusForbidden, "You no longer have access to this LiveReview organization, so nothing was connected.")
	}
	if len(targets) == 0 && state.Mode != ghModeSignin {
		return fail(http.StatusBadRequest, "The LiveReview GitHub App isn't installed on that GitHub account yet. Please try again and choose Install.")
	}

	connected, failed := 0, 0
	for _, inst := range targets {
		connectorID, created, resync, err := s.connectGitHubAppInstallation(ctx, state.OrgID, inst, userToken, explicit)
		if errors.Is(err, storagegithub.ErrAppConnectorDisconnected) || errors.Is(err, storagegithub.ErrAppConnectorOffered) {
			continue // recorded as available: Connect on the GitHub App page connects it
		}
		if err != nil {
			log.Printf("[GitHubApp] bound callback: connecting installation %d to org %d failed: %v", inst.ID, state.OrgID, err)
			if explicit {
				return fail(http.StatusBadGateway, "Could not connect your GitHub installation. Please try again.")
			}
			failed++
			continue
		}
		connected++
		s.syncGitHubAppConnectorAsync(connectorID, created || resync)
		s.auditBoundGitHubAppConnect(ctx, state, isSuperAdmin, connectorID, created, inst)
	}
	if connected == 0 && failed > 0 {
		return fail(http.StatusBadGateway, "Could not connect your GitHub installation. Please try again.")
	}

	// Opened in a new tab from the app: that tab ends here, so the app tab (still open, waiting behind its
	// "Refresh" banner) isn't joined by a second LiveReview tab. The changes above are already saved.
	if state.NewTab {
		msg := "Go back to LiveReview and click Refresh to see your changes."
		if connected == 0 {
			msg = "Go back to LiveReview and click Refresh. Accounts that another LiveReview organization already uses show a Connect button there."
		}
		return s.renderGitHubAppPage(c, http.StatusOK, "Done, you can close this tab", msg, "")
	}

	// Open the org the trip started in, even if another tab switched orgs meanwhile (read and cleared by index.tsx).
	// nosemgrep: go.lang.security.audit.net.cookie-missing-secure.cookie-missing-secure, go.lang.security.audit.net.cookie-missing-httponly.cookie-missing-httponly -- the UI must read it from JS (index.tsx); holds only an org id; Secure whenever HTTPS
	c.SetCookie(&http.Cookie{
		Name: ghOrgCookieName, Value: strconv.FormatInt(state.OrgID, 10), Path: "/",
		MaxAge: 300, Secure: c.Scheme() == "https", SameSite: http.SameSiteLaxMode,
	})
	return c.Redirect(http.StatusFound, "/"+ghReturnHash(state.Return))
}

// auditBoundGitHubAppConnect records a bound connection under the user who started it. It is best effort: the
// connection is already made, and a missing audit row must not strand the user on an error page.
func (s *Server) auditBoundGitHubAppConnect(ctx context.Context, state *ghState, isSuperAdmin bool, connectorID int64, created bool, inst networkgithub.Installation) {
	if s.auditRecorder == nil {
		return
	}
	action := auditlog.ActionConnectorUpdate
	if created {
		action = auditlog.ActionConnectorCreate
	}
	userID := state.UserID
	ev := auditlog.Event{
		OrgID:         state.OrgID,
		ActorUserID:   &userID,
		ActorKind:     auditlog.ActorKindMember,
		ActorCapacity: auditlog.ActorCapacityMember,
		AuthMethod:    "github_app",
		Action:        action,
		ResourceType:  "connector",
		ResourceID:    strconv.FormatInt(connectorID, 10),
		Details:       auditlog.Details("provider", "github_app", "installation_id", inst.ID, "account_login", inst.AccountLogin),
	}
	if isSuperAdmin {
		ev.ActorKind, ev.ActorCapacity = auditlog.ActorKindSuperAdmin, auditlog.ActorCapacityAdmin
	}
	if err := s.auditRecorder.Record(ctx, ev); err != nil {
		log.Printf("[GitHubApp] bound callback: audit for connector %d failed: %v", connectorID, err)
	}
}

// ghSrcLaunchTrial is the /gh-login?src= value of the Product Hunt launch CTA. New orgs created through it may
// run reviews on the LiveReview model while on the Free plan (within its monthly LOC limit).
const ghSrcLaunchTrial = "launch-trial"

// ghSrcAppSumo is the /gh-login?src= value used by the AppSumo redeem page.
const ghSrcAppSumo = "appsumo"

// grantLaunchTrialManagedAI records that grant and adds the org's "LiveReview AI Model" connector. A failure only
// logs: sign-in carries on and the user can still add their own AI key.
func (s *Server) grantLaunchTrialManagedAI(ctx context.Context, orgID int64) {
	if err := storagelicense.NewPlanChangeStore(s.db).EnsureOrgBillingState(ctx, orgID, license.PlanFree30K.String()); err != nil {
		log.Printf("[GitHubApp] launch-trial: billing state for org %d failed: %v", orgID, err)
		return
	}
	if err := storageaiconnectors.NewManagedAIStore(s.db).GrantFreeManagedAI(ctx, orgID, aidefault.ProviderName); err != nil {
		log.Printf("[GitHubApp] launch-trial: granting the LiveReview model to org %d failed: %v", orgID, err)
	}
}

// connectGitHubAppInstallation mints an installation token and records the installation as a connector of the org.
// The org gets every repository the installation covers only when this GitHub user can access all of them (whoever
// installed or manages it); otherwise only the ones the user can access, since anyone who merely sees the
// installation (an outside collaborator, say) must not get the rest. GitHub supplies both lists, so nothing here
// trusts the callback URL. explicit (the user just installed or configured it) also reconnects an installation the
// org had disconnected. Without it (a plain sign-in), an installation the org isn't connected to and another org
// already uses is only offered (storagegithub.ErrAppConnectorOffered): the org opts in with Connect. resync is true
// when the connector's repositories need syncing again.
func (s *Server) connectGitHubAppInstallation(ctx context.Context, orgID int64, inst networkgithub.Installation, userToken string, explicit bool) (connectorID int64, created, resync bool, err error) {
	cfg := s.githubApp
	store := storagegithub.NewTokenStore(s.db)
	var before appConnectorScope // the existing connector's scope, if any
	if prev, err := store.GetAppConnectorByInstallation(cfg.BaseURL, inst.ID, orgID); err == nil {
		_ = json.Unmarshal(prev.Metadata, &before)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, false, err
	}

	appJWT, err := networkgithub.MintAppJWT(cfg.AppID, cfg.PrivateKey, time.Now())
	if err != nil {
		return 0, false, false, err
	}
	tok, err := networkgithub.CreateInstallationToken(ctx, cfg.APIBaseURL(), appJWT, inst.ID)
	if err != nil {
		return 0, false, false, err
	}
	userRepos, err := networkgithub.ListUserInstallationRepositoryIDs(ctx, cfg.APIBaseURL(), userToken, inst.ID)
	if err != nil {
		return 0, false, false, fmt.Errorf("listing the user's repositories: %w", err)
	}
	all, err := installationRepositoryIDs(ctx, cfg.APIBaseURL(), tok.Token)
	if err != nil {
		return 0, false, false, fmt.Errorf("listing the installation's repositories: %w", err)
	}

	in := storagegithub.AppConnectorUpsert{
		OrgID: orgID, BaseURL: cfg.BaseURL, InstallationID: inst.ID, AccountLogin: inst.AccountLogin, AccountType: inst.AccountType,
		RepositorySelection: inst.RepositorySelection, AppSlug: cfg.Slug, Token: tok.Token, ExpiresAt: tok.ExpiresAt,
		RepoScope: storagegithub.RepoScopeInstaller, KeepDisconnected: !explicit, OfferIfShared: !explicit,
	}
	if !containsAllIDs(userRepos, all) {
		in.RepoScope, in.AllowedRepoIDs = storagegithub.RepoScopeUser, userRepos
	}
	connectorID, created, err = store.UpsertAppInstallationConnector(in)
	if err != nil {
		return connectorID, false, false, err
	}
	switch {
	case explicit || before.Removed:
		// Just installed or configured (the repositories it grants may have changed), or reconnected.
		return connectorID, created, true, nil
	case before.RepoScope == storagegithub.RepoScopeUser:
		// Widened to every repository, or the user's accessible ones changed.
		return connectorID, created, in.RepoScope != storagegithub.RepoScopeUser || !sameIDSet(before.AllowedRepoIDs, in.AllowedRepoIDs), nil
	default:
		// New (created already syncs) or a live installer connector, which keeps every repository.
		return connectorID, created, false, nil
	}
}

// installationRepositoryIDs lists the ids of every repository an installation covers.
func installationRepositoryIDs(ctx context.Context, apiBase, installationToken string) ([]int64, error) {
	var ids []int64
	cursor := ""
	for page := 0; ; page++ {
		if page == 100 {
			return nil, errors.New("installation lists more than 10000 repositories")
		}
		repos, next, err := networkgithub.ListInstallationRepositories(ctx, apiBase, installationToken, cursor)
		if err != nil {
			return nil, err
		}
		for _, r := range repos {
			ids = append(ids, r.ID)
		}
		if next == "" {
			return ids, nil
		}
		cursor = next
	}
}

// containsAllIDs reports whether have includes every id in want.
func containsAllIDs(have, want []int64) bool {
	set := make(map[int64]bool, len(have))
	for _, id := range have {
		set[id] = true
	}
	for _, id := range want {
		if !set[id] {
			return false
		}
	}
	return true
}

// appConnectorScope reads a GitHub App connector's repository scope from its metadata.
type appConnectorScope struct {
	RepoScope      string  `json:"repo_scope"`
	AllowedRepoIDs []int64 `json:"allowed_repo_ids"`
	Removed        bool    `json:"removed"`
}

func sameIDSet(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[int64]bool, len(a))
	for _, id := range a {
		seen[id] = true
	}
	for _, id := range b {
		if !seen[id] {
			return false
		}
	}
	return true
}

// githubAppSyncTimeout bounds one background repository sync (listing repos, registering them, PR backfill).
const githubAppSyncTimeout = 15 * time.Minute

// syncGitHubAppConnectorAsync discovers the installation's repositories in the background. A sign-in by an
// existing connector only re-syncs when it has no repositories yet, so it doesn't re-queue every PR backfill.
func (s *Server) syncGitHubAppConnectorAsync(connectorID int64, created bool) {
	if s.autoWebhookInstaller == nil {
		return
	}
	if !created {
		names, err := pullrequests.NewStore(s.db).ListRepositoryFullNamesByConnector(connectorID)
		if err == nil && len(names) > 0 {
			return
		}
	}
	go func() {
		// Bounded so a stalled GitHub call can't keep this goroutine alive forever.
		ctx, cancel := context.WithTimeout(context.Background(), githubAppSyncTimeout)
		defer cancel()
		if err := s.autoWebhookInstaller.SyncAppConnector(ctx, int(connectorID)); err != nil {
			log.Printf("[GitHubApp] repository sync failed for connector %d: %v", connectorID, err)
		}
	}()
}

// ---------------------------------------------------------------------------------------------------------
// webhook

const githubAppWebhookMaxBody = 25 << 20 // GitHub caps webhook payloads at 25 MB

func validGitHubSignature(secret string, body []byte, header string) bool {
	if secret == "" || !strings.HasPrefix(header, "sha256=") {
		return false
	}
	got, err := hex.DecodeString(strings.TrimPrefix(header, "sha256="))
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

type githubAppWebhookEnvelope struct {
	Action       string `json:"action"`
	Installation struct {
		ID int64 `json:"id"`
	} `json:"installation"`
	RepositoriesRemoved []struct {
		ID int64 `json:"id"`
	} `json:"repositories_removed"`
	Repository *struct {
		ID int64 `json:"id"`
	} `json:"repository"`
	// The PR a comment belongs to: issue_comment carries it as the issue (whose html_url is the PR's for PR
	// comments), review events as pull_request.
	Issue *struct {
		PullRequest *struct {
			HTMLURL string `json:"html_url"`
		} `json:"pull_request"` // present only when the issue is a pull request
	} `json:"issue"`
	PullRequest *struct {
		HTMLURL string `json:"html_url"`
	} `json:"pull_request"`
}

func (s *Server) gitHubAppWebhookHandler(authMiddleware *auth.AuthMiddleware) echo.HandlerFunc {
	return func(c echo.Context) error {
		body, err := io.ReadAll(io.LimitReader(c.Request().Body, githubAppWebhookMaxBody))
		if err != nil {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "failed to read body"})
		}
		if !validGitHubSignature(s.githubApp.WebhookSecret, body, c.Request().Header.Get("X-Hub-Signature-256")) {
			return c.JSON(http.StatusUnauthorized, map[string]string{"error": "invalid_signature"})
		}

		var env githubAppWebhookEnvelope
		if err := json.Unmarshal(body, &env); err != nil {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		}
		event := c.Request().Header.Get("X-GitHub-Event")
		ignored := func(reason string) error {
			return c.JSON(http.StatusOK, map[string]string{"status": "ignored", "reason": reason})
		}
		if event == "ping" || env.Installation.ID == 0 {
			return ignored("no_installation")
		}

		// Several orgs can share one installation, each with its own connector.
		store := storagegithub.NewTokenStore(s.db)
		recs, err := store.ListAppConnectorsByInstallation(s.githubApp.BaseURL, env.Installation.ID)
		if err != nil {
			log.Printf("[GitHubApp] webhook connector lookup failed: %v", err)
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		}
		if len(recs) == 0 {
			return ignored("unknown_installation") // 200 so GitHub does not retry
		}

		switch event {
		case "installation":
			return s.handleGitHubAppInstallationEvent(c, store, recs, env)
		case "installation_repositories":
			return s.handleGitHubAppRepositoriesEvent(c, recs, env)
		}

		// The orgs this event is for: live connectors that cover the repository (a user-scoped one only covers
		// the repositories its user can access), oldest first.
		var targets []storagegithub.IntegrationTokenRecord
		for _, rec := range recs {
			if appConnectorCovers(rec.Metadata, env.Repository) {
				targets = append(targets, rec)
			}
		}
		if len(targets) == 0 {
			return ignored("installation_inactive")
		}

		// One org handles the event through the normal pipeline: the oldest connector, or for comments the org
		// that reviewed this PR most recently (so replies come from that org and its AI provider).
		target := targets[0]
		if prURL := env.prURL(); prURL != "" && event != "pull_request" && len(targets) > 1 {
			ids := make([]int64, len(targets))
			for i, rec := range targets {
				ids[i] = rec.ID
			}
			id, err := store.LatestReviewConnector(ids, prURL)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				log.Printf("[GitHubApp] webhook: finding the reviewing org failed: %v", err)
				return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal_error"})
			}
			for _, rec := range targets {
				if rec.ID == id {
					target = rec
				}
			}
		}
		// The other orgs only need their copy of the PR list updated. A failure there must not block the org
		// handling the event; the periodic PR reconciliation sweep catches those copies up.
		if event == "pull_request" && len(targets) > 1 {
			if err := s.queueSharedPullRequestState(c, body, targets[1:]); err != nil {
				log.Printf("[GitHubApp] webhook: updating other orgs' PR failed: %v", err)
			}
		}

		// Everything else (pull_request, comments, ...) is processed exactly like a PAT connector's webhook.
		if err := authMiddleware.SetConnectorOrgContext(c, target.ID); err != nil {
			return err
		}
		c.Request().Body = io.NopCloser(bytes.NewReader(body)) // the orchestrator reads the body again
		c.Set(webhookVerifiedKey, true)                        // the App signature was checked above
		return s.WebhookOrchestratorV2Handler(c)
	}
}

// prURL is the pull request a comment or review event belongs to ("" for anything else).
func (env githubAppWebhookEnvelope) prURL() string {
	if env.PullRequest != nil && env.PullRequest.HTMLURL != "" {
		return env.PullRequest.HTMLURL
	}
	if env.Issue != nil && env.Issue.PullRequest != nil {
		return env.Issue.PullRequest.HTMLURL
	}
	return ""
}

// appConnectorCovers reports whether a GitHub App connector is live and may act on the repository: installer
// connectors cover every repository, user-scoped ones only their allowed list. Events without a repository are
// covered by every live connector.
func appConnectorCovers(metadata []byte, repo *struct {
	ID int64 `json:"id"`
}) bool {
	var meta struct {
		appConnectorScope
		Suspended bool `json:"suspended"`
	}
	if json.Unmarshal(metadata, &meta) != nil || meta.Removed || meta.Suspended {
		return false
	}
	if repo == nil || meta.RepoScope != storagegithub.RepoScopeUser {
		return true
	}
	for _, id := range meta.AllowedRepoIDs {
		if id == repo.ID {
			return true
		}
	}
	return false
}

// queueSharedPullRequestState updates the PR in each of these orgs (connectors sharing the installation with the one
// that handles the event).
func (s *Server) queueSharedPullRequestState(c echo.Context, body []byte, recs []storagegithub.IntegrationTokenRecord) error {
	if s.jobQueue == nil {
		return errors.New("job queue not initialized")
	}
	ev, matched, err := (&githubprovider.GitHubV2Provider{}).ConvertPullRequestStateEvent(
		map[string]string{"X-GitHub-Event": "pull_request"}, body)
	if err != nil || !matched {
		return err // not a state change (e.g. review_requested): nothing to update
	}
	for _, rec := range recs {
		if err := s.jobQueue.QueueSharedPRStateSyncJob(c.Request().Context(), rec.OrgID, rec.ID, "github", *ev); err != nil {
			return err
		}
	}
	return nil
}

// handleGitHubAppInstallationEvent applies an installation's deletion or suspension to every org's connector for it.
func (s *Server) handleGitHubAppInstallationEvent(c echo.Context, store *storagegithub.TokenStore, recs []storagegithub.IntegrationTokenRecord, env githubAppWebhookEnvelope) error {
	yes, no := true, false
	failed := false // keep going so one connector's failure doesn't leave the others unchanged
	for _, rec := range recs {
		var err error
		switch env.Action {
		case "deleted":
			if err = store.SetAppConnectorFlags(rec.ID, &yes, nil); err == nil {
				// Nothing can sync a removed installation; drop its repositories rather than failing every sweep.
				err = pullrequests.NewStore(s.db).DeleteRepositoriesByConnector(rec.ID)
			}
		case "suspend":
			err = store.SetAppConnectorFlags(rec.ID, nil, &yes)
		case "unsuspend":
			err = store.SetAppConnectorFlags(rec.ID, nil, &no)
		}
		if err != nil {
			log.Printf("[GitHubApp] installation %q event failed for connector %d: %v", env.Action, rec.ID, err)
			failed = true
		}
	}
	if failed {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal_error"})
	}
	return c.JSON(http.StatusOK, map[string]string{"status": "ok", "event": "installation." + env.Action})
}

// handleGitHubAppRepositoriesEvent applies repositories added to or removed from the installation to every org
// using it (a user-scoped org only picks up added ones its user may access).
func (s *Server) handleGitHubAppRepositoriesEvent(c echo.Context, recs []storagegithub.IntegrationTokenRecord, env githubAppWebhookEnvelope) error {
	store := pullrequests.NewStore(s.db)
	for _, rec := range recs {
		if !appConnectorCovers(rec.Metadata, nil) {
			continue
		}
		switch env.Action {
		case "added":
			s.syncGitHubAppConnectorAsync(rec.ID, true)
		case "removed":
			for _, r := range env.RepositoriesRemoved {
				if err := store.DeleteRepositoryByProviderID(rec.ID, strconv.FormatInt(r.ID, 10)); err != nil {
					log.Printf("[GitHubApp] removing repository %d from connector %d failed: %v", r.ID, rec.ID, err)
					return c.JSON(http.StatusInternalServerError, map[string]string{"error": "internal_error"})
				}
			}
		}
	}
	return c.JSON(http.StatusOK, map[string]string{"status": "ok", "event": "installation_repositories." + env.Action})
}

// ---------------------------------------------------------------------------------------------------------
// demo (get-started page data)

type githubAppDemoInstallation struct {
	ConnectorID         int64  `json:"connector_id"`
	AccountLogin        string `json:"account_login"`
	AccountType         string `json:"account_type"`
	RepositorySelection string `json:"repository_selection"`
	SettingsURL         string `json:"settings_url"`
	// RepoScope is "user" when this org only gets the repositories its GitHub user can access (the App was
	// installed by someone else), otherwise "installer".
	RepoScope string `json:"repo_scope"`
	// OtherOrgs counts the other LiveReview orgs using this installation.
	OtherOrgs int `json:"other_orgs"`
	// OtherAccounts lists those orgs' owners, masked ("at•••@gmail.com"): enough to recognise a teammate, not
	// to contact them. Full addresses never leave the server.
	OtherAccounts []string `json:"other_accounts"`
}

// githubAppDemoAvailable is an installation the org can connect in one click (GitHubAppConnect).
type githubAppDemoAvailable struct {
	ConnectorID  int64  `json:"connector_id"`
	AccountLogin string `json:"account_login"`
	AccountType  string `json:"account_type"`
	// State is "offered" (someone in another LiveReview org installed it; this org never connected it) or
	// "disconnected" (this org disconnected it).
	State string `json:"state"`
	// RepoScope is the scope Connect gives, as in githubAppDemoInstallation.
	RepoScope     string   `json:"repo_scope"`
	OtherOrgs     int      `json:"other_orgs"`
	OtherAccounts []string `json:"other_accounts"`
}

type githubAppDemoRepo struct {
	FullName string `json:"full_name"`
	WebURL   string `json:"web_url"`
	Private  bool   `json:"private"`
}

type githubAppDemoPull struct {
	RepoFullName string    `json:"repo_full_name"`
	Number       int       `json:"number"`
	Title        string    `json:"title"`
	WebURL       string    `json:"web_url"`
	Author       string    `json:"author"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type githubAppDemoResponse struct {
	Connected     bool                        `json:"connected"`
	Installations []githubAppDemoInstallation `json:"installations"`
	// Available lists installations the org isn't connected to but can connect (no GitHub calls are made for them).
	Available        []githubAppDemoAvailable `json:"available"`
	Repositories     []githubAppDemoRepo      `json:"repositories"`
	OpenPullRequests []githubAppDemoPull      `json:"open_pull_requests"`
}

const (
	githubAppDemoMaxRepos     = 5
	githubAppDemoPullsPerRepo = 5
	githubAppDemoMaxPulls     = 20
)

// GitHubAppDemo returns what the get-started page shows: the org's App installations, their repositories and
// open pull requests. It reads GitHub live because the background repository sync may still be running right
// after install. The org comes from the authenticated org context, never from the request.
func (s *Server) GitHubAppDemo(c echo.Context) error {
	orgID, ok := auth.GetOrgIDFromContext(c)
	if !ok {
		return c.JSON(http.StatusUnauthorized, map[string]string{"error": "Org context not found"})
	}
	resp := githubAppDemoResponse{
		Installations: []githubAppDemoInstallation{}, Available: []githubAppDemoAvailable{},
		Repositories: []githubAppDemoRepo{}, OpenPullRequests: []githubAppDemoPull{},
	}

	cfg := s.githubApp
	store := storagegithub.NewTokenStore(s.db)
	records, err := store.ListAppConnectorsForOrg(orgID)
	if err != nil {
		log.Printf("[GitHubApp] demo: list connectors failed: %v", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to load GitHub connections"})
	}

	// ?light=1 answers only "is a GitHub App connected?" (no GitHub calls) - used for nav visibility and banners.
	light := c.QueryParam("light") == "1"

	ctx, cancel := context.WithTimeout(c.Request().Context(), 20*time.Second)
	defer cancel()
	reposForPulls := []string{}
	pullTokens := map[string]string{}
	for i := range records {
		rec := &records[i]
		var meta struct {
			appConnectorScope
			InstallationID      int64  `json:"installation_id"`
			AccountLogin        string `json:"account_login"`
			AccountType         string `json:"account_type"`
			RepositorySelection string `json:"repository_selection"`
			Suspended           bool   `json:"suspended"`
		}
		_ = json.Unmarshal(rec.Metadata, &meta)
		if meta.Suspended {
			// Not usable until unsuspended on GitHub; the full answer skips it too (no token can be minted).
			continue
		}
		scope := demoRepoScope(meta.RepoScope)
		others, otherAccounts, err := otherOrgsUsingInstallation(store, cfg.BaseURL, meta.InstallationID, orgID)
		if err != nil {
			log.Printf("[GitHubApp] demo: looking up other orgs for connector %d failed: %v", rec.ID, err)
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to load GitHub connections"})
		}

		var token string
		if !light {
			var err error
			if token, err = githubapp.ConnectorTokenWith(ctx, cfg, store, rec); err != nil {
				log.Printf("[GitHubApp] demo: connector %d unusable: %v", rec.ID, err)
				continue
			}
		}
		resp.Connected = true
		resp.Installations = append(resp.Installations, githubAppDemoInstallation{
			ConnectorID: rec.ID, AccountLogin: meta.AccountLogin, AccountType: meta.AccountType,
			RepositorySelection: meta.RepositorySelection, SettingsURL: cfg.InstallationSettingsURL(meta.AccountType, meta.AccountLogin, meta.InstallationID),
			RepoScope: scope, OtherOrgs: others, OtherAccounts: otherAccounts,
		})
		if light {
			continue
		}
		repos, _, err := networkgithub.ListInstallationRepositories(ctx, cfg.APIBaseURL(), token, "")
		if err != nil {
			log.Printf("[GitHubApp] demo: listing repositories for connector %d failed: %v", rec.ID, err)
			continue
		}
		allowed := map[int64]bool{}
		for _, id := range meta.AllowedRepoIDs {
			allowed[id] = true
		}
		for _, r := range repos {
			if scope == storagegithub.RepoScopeUser && !allowed[r.ID] {
				continue
			}
			resp.Repositories = append(resp.Repositories, githubAppDemoRepo{FullName: r.FullName, WebURL: r.HTMLURL, Private: r.Private})
			if len(reposForPulls) < githubAppDemoMaxRepos {
				reposForPulls = append(reposForPulls, r.FullName)
				pullTokens[r.FullName] = token
			}
		}
	}

	available, err := store.ListNotConnectedAppConnectorsForOrg(orgID)
	if err != nil {
		log.Printf("[GitHubApp] demo: list available connectors failed: %v", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to load GitHub connections"})
	}
	for _, rec := range available {
		var meta struct {
			appConnectorScope
			InstallationID int64  `json:"installation_id"`
			AccountLogin   string `json:"account_login"`
			AccountType    string `json:"account_type"`
			Offered        bool   `json:"offered"`
		}
		_ = json.Unmarshal(rec.Metadata, &meta)
		others, otherAccounts, err := otherOrgsUsingInstallation(store, cfg.BaseURL, meta.InstallationID, orgID)
		if err != nil {
			log.Printf("[GitHubApp] demo: looking up other orgs for connector %d failed: %v", rec.ID, err)
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to load GitHub connections"})
		}
		state := "disconnected"
		if meta.Offered {
			state = "offered"
		}
		resp.Available = append(resp.Available, githubAppDemoAvailable{
			ConnectorID: rec.ID, AccountLogin: meta.AccountLogin, AccountType: meta.AccountType, State: state,
			RepoScope: demoRepoScope(meta.RepoScope), OtherOrgs: others, OtherAccounts: otherAccounts,
		})
	}

	for _, full := range reposForPulls {
		pulls, err := networkgithub.ListOpenPulls(ctx, cfg.APIBaseURL(), pullTokens[full], full, githubAppDemoPullsPerRepo)
		if err != nil {
			log.Printf("[GitHubApp] demo: listing pulls for %s failed: %v", full, err)
			continue
		}
		for _, p := range pulls {
			resp.OpenPullRequests = append(resp.OpenPullRequests, githubAppDemoPull{
				RepoFullName: full, Number: p.Number, Title: p.Title, WebURL: p.HTMLURL, Author: p.AuthorLogin, UpdatedAt: p.UpdatedAt,
			})
		}
	}
	sort.SliceStable(resp.OpenPullRequests, func(i, j int) bool {
		return resp.OpenPullRequests[i].UpdatedAt.After(resp.OpenPullRequests[j].UpdatedAt)
	})
	if len(resp.OpenPullRequests) > githubAppDemoMaxPulls {
		resp.OpenPullRequests = resp.OpenPullRequests[:githubAppDemoMaxPulls]
	}
	return c.JSON(http.StatusOK, resp)
}

func demoRepoScope(scope string) string {
	if scope == storagegithub.RepoScopeUser {
		return storagegithub.RepoScopeUser
	}
	return storagegithub.RepoScopeInstaller
}

// otherOrgsUsingInstallation counts the other orgs with a live connector for the installation and lists their
// owners' emails, masked.
func otherOrgsUsingInstallation(store *storagegithub.TokenStore, baseURL string, installationID, orgID int64) (int, []string, error) {
	n, err := store.CountOtherOrgsUsingInstallation(baseURL, installationID, orgID)
	if err != nil {
		return 0, nil, err
	}
	emails, err := store.OtherOrgOwnerEmailsForInstallation(baseURL, installationID, orgID)
	if err != nil {
		return 0, nil, err
	}
	masked := make([]string, 0, len(emails))
	for _, e := range emails {
		masked = append(masked, maskEmail(e))
	}
	return n, masked, nil
}

// maskEmail keeps the first two characters of the name and the domain: "athreyac4@gmail.com" -> "at•••@gmail.com"
// (one character when the name is that short).
func maskEmail(email string) string {
	at := strings.LastIndex(email, "@")
	if at < 1 {
		return "•••"
	}
	name := []rune(email[:at])
	keep := 2
	if len(name) <= 2 {
		keep = 1
	}
	return string(name[:keep]) + "•••" + email[at:]
}

// ---------------------------------------------------------------------------------------------------------
// error page

var githubAppErrorTemplate = template.Must(template.New("gh-app-error").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>LiveReview</title>
<style>
:root{--bg:#f6f7f9;--fg:#111827;--muted:#4b5563;--card:#fff;--accent:#2563eb;--border:#e5e7eb}
@media (prefers-color-scheme:dark){:root{--bg:#0b1020;--fg:#e5e7eb;--muted:#9ca3af;--card:#111827;--accent:#60a5fa;--border:#1f2937}}
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:var(--bg);color:var(--fg);font:16px/1.5 system-ui,sans-serif;padding:16px}
main{max-width:30rem;background:var(--card);border:1px solid var(--border);border-radius:12px;padding:28px}
h1{font-size:1.25rem;margin:0 0 8px}p{color:var(--muted);margin:0 0 20px}
a.btn{display:inline-block;background:var(--accent);color:#fff;text-decoration:none;padding:10px 18px;border-radius:8px;font-weight:600}
a.alt{margin-left:14px;color:var(--accent)}
</style></head><body><main>
<h1>{{.Title}}</h1><p>{{.Message}}</p>
{{if .Done}}{{else if .BackURL}}<a class="btn" href="{{.BackURL}}">Back to LiveReview</a>{{else}}<a class="btn" href="/#/gh-login">Try again</a><a class="alt" href="/">Other ways to sign in</a>{{end}}
</main></body></html>`))

// githubAppErrorPage renders a small self-contained error page; the GitHub round trip is a browser navigation,
// so a JSON error would just strand the user.
func (s *Server) githubAppErrorPage(c echo.Context, status int, message string) error {
	return s.renderGitHubAppErrorPage(c, status, message, "")
}

// githubAppBoundErrorPage is githubAppErrorPage for a round trip started inside the app: the user is still signed
// in, so the button goes back to the page they started on instead of the sign-in page.
func (s *Server) githubAppBoundErrorPage(c echo.Context, state *ghState, status int, message string) error {
	return s.renderGitHubAppErrorPage(c, status, message, "/"+ghReturnHash(state.Return))
}

func (s *Server) renderGitHubAppErrorPage(c echo.Context, status int, message, backURL string) error {
	return s.renderGitHubAppPageData(c, status, map[string]any{"Title": "LiveReview", "Message": message, "BackURL": backURL})
}

// renderGitHubAppPage is the same page for an outcome with nothing to click (for example "close this tab").
func (s *Server) renderGitHubAppPage(c echo.Context, status int, title, message, backURL string) error {
	return s.renderGitHubAppPageData(c, status, map[string]any{"Title": title, "Message": message, "BackURL": backURL, "Done": backURL == ""})
}

func (s *Server) renderGitHubAppPageData(c echo.Context, status int, data map[string]any) error {
	var buf bytes.Buffer
	if err := githubAppErrorTemplate.Execute(&buf, data); err != nil {
		return c.String(status, fmt.Sprint(data["Message"]))
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.HTMLBlob(status, buf.Bytes())
}
