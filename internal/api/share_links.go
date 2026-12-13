package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"github.com/livereview/internal/api/auth"
	"github.com/livereview/internal/auditlog"
	"github.com/livereview/internal/blobstore"
	"github.com/livereview/storage/sharelinks"
	"github.com/rs/zerolog/log"
	"golang.org/x/time/rate"
)

const (
	shareTokenHeader = "X-Share-Token"
	shareTokenPrefix = "lrs_"
	// shareGuestContextKey marks a request made through a share link, so
	// handlers can refuse to spend the org's resources on it.
	shareGuestContextKey = "share_guest"
	maxShareExpiryDays   = 3650
)

func newShareToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return shareTokenPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

func hashShareToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func isShareGuest(c echo.Context) bool {
	guest, _ := c.Get(shareGuestContextKey).(bool)
	return guest
}

// shareReview resolves the :id path parameter against the caller's org. ok is
// false once a response has been written.
func (s *Server) shareReview(c echo.Context, orgID int64) (*Review, bool, error) {
	reviewID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || reviewID <= 0 {
		return nil, false, JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid review id")
	}
	review, err := NewReviewManager(s.db).GetReviewForOrg(reviewID, orgID)
	if err != nil {
		return nil, false, JSONErrorWithEnvelope(c, http.StatusNotFound, "review not found")
	}
	return review, true, nil
}

// shareLinksForCaller fills in what this caller may see and do. The URL token
// is returned to signed-in users only, never to API keys.
func (s *Server) shareLinksForCaller(c echo.Context, links []sharelinks.Link) []sharelinks.Link {
	pc := auth.MustGetPermissionContext(c)
	method, _ := c.Get(authMethodContextKey).(string)
	owner := pc.RequireOrgOwner() == nil
	for i := range links {
		links[i].CanRevoke = owner || links[i].CreatedBy == pc.GetUserID()
		if method != authMethodSession || s.shareBox == nil {
			continue
		}
		token, err := s.shareBox.Decrypt(links[i].TokenEncrypted)
		if err != nil {
			// JWT_SECRET changed: the link still works but cannot be shown.
			log.Warn().Err(err).Int64("share_link_id", links[i].ID).Msg("share: cannot decrypt link token")
			continue
		}
		links[i].Token = token
	}
	return links
}

// snapshotSharedDiff stores the review's diff as an artifact when it is only
// available from the git provider, so guests never trigger a fetch made with
// the org's credentials. It reports whether guests will have a diff.
func (s *Server) snapshotSharedDiff(ctx context.Context, orgID int64, review *Review) bool {
	meta := map[string]interface{}{}
	if len(review.Metadata) > 0 {
		_ = json.Unmarshal(review.Metadata, &meta)
	}
	diffs, live := s.resolvePreloadedChanges(ctx, orgID, review.ID, review, NewReviewManager(s.db), meta)
	if len(diffs) == 0 {
		return false
	}
	if !live {
		return true
	}
	payload, err := json.Marshal(diffs)
	if err == nil {
		err = blobstore.SaveArtifact(ctx, s.db, orgID, review.ID, blobstore.ArtifactPreloadedChanges, payload)
	}
	if err != nil {
		log.Warn().Err(err).Int64("review_id", review.ID).Msg("share: failed to snapshot diff")
		return false
	}
	return true
}

// CreateShareLink: POST /api/v1/reviews/:id/share-links (session only).
// expires_in_days omitted means the org default; 0 means never.
func (s *Server) CreateShareLink(c echo.Context) error {
	if method, _ := c.Get(authMethodContextKey).(string); method != authMethodSession {
		return requireSession(c)
	}
	pc := auth.MustGetPermissionContext(c)
	orgID := pc.GetOrgID()
	review, ok, err := s.shareReview(c, orgID)
	if !ok {
		return err
	}
	var body struct {
		ExpiresInDays *int `json:"expires_in_days"`
	}
	if err := c.Bind(&body); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid request body")
	}

	ctx := c.Request().Context()
	store := sharelinks.NewStore(s.db)
	settings, err := store.Settings(ctx, orgID)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to load sharing settings")
	}
	if !settings.Enabled {
		return JSONErrorWithEnvelope(c, http.StatusForbidden, "review sharing is turned off for this organization")
	}
	days := body.ExpiresInDays
	if days == nil {
		days = settings.DefaultExpiryDays
	}
	var expiresAt *time.Time
	if days != nil {
		if *days < 0 || *days > maxShareExpiryDays {
			return JSONErrorWithEnvelope(c, http.StatusBadRequest, "expires_in_days must be between 0 and 3650")
		}
		if *days > 0 {
			t := time.Now().UTC().AddDate(0, 0, *days)
			expiresAt = &t
		}
	}

	token, err := newShareToken()
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to create link")
	}
	encrypted := ""
	if s.shareBox != nil {
		if encrypted, err = s.shareBox.Encrypt(token); err != nil {
			return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to create link")
		}
	}
	diffAvailable := s.snapshotSharedDiff(ctx, orgID, review)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to create link")
	}
	defer func() { _ = tx.Rollback() }()
	link, err := store.CreateTx(ctx, tx, orgID, review.ID, pc.GetUserID(), hashShareToken(token), encrypted, expiresAt)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to create link")
	}
	if err := s.auditRecorder.RecordTxEcho(c, tx, auditlog.Event{
		OrgID: orgID, Action: auditlog.ActionReviewShareCreate,
		ResourceID: strconv.FormatInt(review.ID, 10),
		Details:    auditlog.Details("share_link_id", link.ID, "expires_at", expiresAt),
	}); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to create link")
	}
	if err := tx.Commit(); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to create link")
	}
	return JSONWithEnvelope(c, http.StatusCreated, map[string]interface{}{
		"link": link, "token": token, "diff_available": diffAvailable,
	})
}

// ListReviewShareLinks: GET /api/v1/reviews/:id/share-links
func (s *Server) ListReviewShareLinks(c echo.Context) error {
	pc := auth.MustGetPermissionContext(c)
	orgID := pc.GetOrgID()
	review, ok, err := s.shareReview(c, orgID)
	if !ok {
		return err
	}
	store := sharelinks.NewStore(s.db)
	links, err := store.List(c.Request().Context(), orgID, review.ID)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to list links")
	}
	settings, err := store.Settings(c.Request().Context(), orgID)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to load sharing settings")
	}
	return JSONWithEnvelope(c, http.StatusOK, map[string]interface{}{"links": s.shareLinksForCaller(c, links), "settings": settings})
}

// RevokeShareLink: DELETE /api/v1/reviews/:id/share-links/:link_id (session
// only). Members revoke their own links; owners revoke any.
func (s *Server) RevokeShareLink(c echo.Context) error {
	if method, _ := c.Get(authMethodContextKey).(string); method != authMethodSession {
		return requireSession(c)
	}
	pc := auth.MustGetPermissionContext(c)
	orgID := pc.GetOrgID()
	review, ok, err := s.shareReview(c, orgID)
	if !ok {
		return err
	}
	linkID, err := strconv.ParseInt(c.Param("link_id"), 10, 64)
	if err != nil || linkID <= 0 {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid link id")
	}
	onlyCreator := pc.GetUserID()
	if pc.RequireOrgOwner() == nil {
		onlyCreator = 0
	}

	ctx := c.Request().Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to revoke link")
	}
	defer func() { _ = tx.Rollback() }()
	err = sharelinks.NewStore(s.db).RevokeTx(ctx, tx, orgID, review.ID, linkID, pc.GetUserID(), onlyCreator)
	if errors.Is(err, sharelinks.ErrNotFound) {
		return JSONErrorWithEnvelope(c, http.StatusNotFound, "link not found")
	}
	if err == nil {
		err = s.auditRecorder.RecordTxEcho(c, tx, auditlog.Event{
			OrgID: orgID, Action: auditlog.ActionReviewShareRevoke,
			ResourceID: strconv.FormatInt(review.ID, 10),
			Details:    auditlog.Details("share_link_id", linkID),
		})
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to revoke link")
	}
	return JSONWithEnvelope(c, http.StatusOK, map[string]interface{}{"status": "revoked"})
}

// ListOrgShareLinks: GET /api/v1/orgs/:org_id/share-links (owner).
func (s *Server) ListOrgShareLinks(c echo.Context) error {
	pc := auth.MustGetPermissionContext(c)
	if err := pc.RequireOrgOwner(); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusForbidden, err.Error())
	}
	links, err := sharelinks.NewStore(s.db).List(c.Request().Context(), pc.GetOrgID(), 0)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to list links")
	}
	return JSONWithEnvelope(c, http.StatusOK, map[string]interface{}{"links": s.shareLinksForCaller(c, links)})
}

// GetShareSettings: GET /api/v1/orgs/:org_id/share-settings (owner).
func (s *Server) GetShareSettings(c echo.Context) error {
	pc := auth.MustGetPermissionContext(c)
	if err := pc.RequireOrgOwner(); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusForbidden, err.Error())
	}
	settings, err := sharelinks.NewStore(s.db).Settings(c.Request().Context(), pc.GetOrgID())
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to load sharing settings")
	}
	return JSONWithEnvelope(c, http.StatusOK, map[string]interface{}{"settings": settings})
}

// PutShareSettings: PUT /api/v1/orgs/:org_id/share-settings (owner, session only).
func (s *Server) PutShareSettings(c echo.Context) error {
	pc, ok, err := requireSessionOwner(c)
	if !ok {
		return err
	}
	var body sharelinks.Settings
	if err := c.Bind(&body); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid request body")
	}
	if d := body.DefaultExpiryDays; d != nil && (*d <= 0 || *d > maxShareExpiryDays) {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "Default expiry must be between 1 and 3650 days, or empty for no expiry")
	}

	orgID := pc.GetOrgID()
	ctx := c.Request().Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to save sharing settings")
	}
	defer func() { _ = tx.Rollback() }()
	err = sharelinks.NewStore(s.db).SaveSettingsTx(ctx, tx, orgID, body)
	if err == nil {
		err = s.auditRecorder.RecordTxEcho(c, tx, auditlog.Event{
			OrgID: orgID, Action: auditlog.ActionSettingsReviewSharing,
			Details: auditlog.Details("enabled", body.Enabled, "default_expiry_days", body.DefaultExpiryDays),
		})
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to save sharing settings")
	}
	return JSONWithEnvelope(c, http.StatusOK, map[string]interface{}{"settings": body})
}

// requireShareLink authenticates a guest by share token and scopes the request
// to that one review. Every failure is the same 404, so a caller cannot tell
// an expired or revoked link from one that never existed.
func (s *Server) requireShareLink(perLink middleware.RateLimiterStore, next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		h := c.Response().Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		notFound := func() error {
			return c.JSON(http.StatusNotFound, map[string]string{"error": "this share link is not available"})
		}

		token := strings.TrimSpace(c.Request().Header.Get(shareTokenHeader))
		if !strings.HasPrefix(token, shareTokenPrefix) || len(token) > 128 {
			return notFound()
		}
		ctx := c.Request().Context()
		store := sharelinks.NewStore(s.db)
		link, err := store.Resolve(ctx, hashShareToken(token))
		if errors.Is(err, sharelinks.ErrNotFound) {
			return notFound()
		}
		if err != nil {
			log.Error().Err(err).Msg("share: failed to resolve link")
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to open share link"})
		}

		if allowed, _ := perLink.Allow(strconv.FormatInt(link.ID, 10)); !allowed {
			return c.JSON(http.StatusTooManyRequests, map[string]string{"error": "too many requests for this link, try again shortly"})
		}

		reviewID := strconv.FormatInt(link.ReviewID, 10)
		for _, name := range c.ParamNames() {
			if (name == "id" || name == "review_id") && c.Param(name) != reviewID {
				return notFound()
			}
		}

		c.Set("org_id", link.OrgID)
		c.Set(shareGuestContextKey, true)
		c.Set("share_link", link)

		if fresh, err := store.TouchView(ctx, link.ID); err != nil {
			log.Warn().Err(err).Int64("share_link_id", link.ID).Msg("share: failed to count view")
		} else if fresh {
			if err := s.auditRecorder.RecordEcho(c, auditlog.Event{
				OrgID: link.OrgID, Action: auditlog.ActionReviewShareView, ResourceID: reviewID,
				Details: auditlog.Details("share_link_id", link.ID),
			}); err != nil {
				log.Warn().Err(err).Int64("share_link_id", link.ID).Msg("share: failed to audit view")
			}
		}
		return next(c)
	}
}

// getSharedLink tells the guest page which review its token opens.
func (s *Server) getSharedLink(c echo.Context) error {
	link, _ := c.Get("share_link").(sharelinks.Link)
	return c.JSON(http.StatusOK, map[string]interface{}{"review_id": link.ReviewID, "expires_at": link.ExpiresAt})
}

// registerShareRoutes adds the unauthenticated guest API. Each route is listed
// explicitly and reuses the member handler behind a response filter.
func (s *Server) registerShareRoutes(v1 *echo.Group) {
	shared := v1.Group("/shared")
	shared.Use(middleware.RateLimiter(middleware.NewRateLimiterMemoryStoreWithConfig(
		middleware.RateLimiterMemoryStoreConfig{Rate: rate.Limit(20), Burst: 100, ExpiresIn: 3 * time.Minute})))
	// Per link as well as per IP: a forwarded-for header can be spoofed, the
	// link cannot. A page load is about 15 requests, then slow polling. The
	// store is made here, once: Echo re-runs middleware funcs on every request.
	perLink := middleware.NewRateLimiterMemoryStoreWithConfig(
		middleware.RateLimiterMemoryStoreConfig{Rate: rate.Limit(10), Burst: 100, ExpiresIn: 3 * time.Minute})
	shared.Use(func(next echo.HandlerFunc) echo.HandlerFunc { return s.requireShareLink(perLink, next) })

	events := NewReviewEventsHandler(s.db)
	text := guestFilter{maskEmails: true}
	code := guestFilter{}

	shared.GET("/link", s.getSharedLink)
	shared.GET("/reviews/:id", guestFilter{maskEmails: true, review: true}.filtered(s.getReviewByID))
	shared.GET("/reviews/:id/events", text.filtered(events.GetReviewEvents))
	shared.GET("/reviews/:id/events/:type", text.filtered(events.GetReviewEventsByType))
	shared.GET("/reviews/:id/summary", text.filtered(events.GetReviewSummary))
	shared.GET("/reviews/:id/accounting", guestFilter{maskEmails: true, accounting: true}.filtered(events.GetReviewAccounting))
	shared.GET("/reviews/:id/commits", text.filtered(s.GetReviewCommits))
	shared.GET("/reviews/:id/policy-log", text.filtered(s.getReviewPolicyLog))
	shared.GET("/diff-review/:review_id", code.filtered(s.GetDiffReviewStatus))
	shared.GET("/diff-review/:review_id/artifacts/:artifact_type", code.filtered(s.GetDiffReviewArtifact))
	shared.GET("/security-standards/reviews/:id", text.filtered(s.GetReviewSecurityReport))
}
