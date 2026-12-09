package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/livereview/internal/api/auth"
	"github.com/livereview/internal/auditlog"
	"github.com/livereview/internal/securitystandards"
)

// GetReviewSecurityReport returns the standards report (what was checked,
// per-standard counters, violations) for a review in the caller's org.
// GET /api/v1/security-standards/reviews/:id
func (s *Server) GetReviewSecurityReport(c echo.Context) error {
	orgID, ok := auth.GetOrgIDFromContext(c)
	if !ok {
		return JSONErrorWithEnvelope(c, http.StatusUnauthorized, "org context required")
	}
	reviewID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || reviewID <= 0 {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid review id")
	}
	rep, err := securitystandards.LoadReviewReport(c.Request().Context(), s.db, orgID, reviewID)
	if errors.Is(err, securitystandards.ErrReviewNotFound) {
		return JSONErrorWithEnvelope(c, http.StatusNotFound, "review not found")
	}
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to load report")
	}
	certs, err := s.listReviewCertificates(c, orgID, reviewID)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to load certificates")
	}
	return JSONWithEnvelope(c, http.StatusOK, map[string]interface{}{"report": rep, "certificates": certs})
}

type certificateListItem struct {
	ID          string `json:"id"`
	IssuedAt    string `json:"issued_at"`
	ContentHash string `json:"content_hash"`
	Result      string `json:"result"`
}

func (s *Server) listReviewCertificates(c echo.Context, orgID, reviewID int64) ([]certificateListItem, error) {
	rows, err := s.db.QueryContext(c.Request().Context(), `
		SELECT id, issued_at, content_hash, payload->>'result'
		FROM scan_certificates WHERE org_id = $1 AND review_id = $2 ORDER BY issued_at DESC`, orgID, reviewID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []certificateListItem{}
	for rows.Next() {
		var it certificateListItem
		var issued time.Time
		if err := rows.Scan(&it.ID, &issued, &it.ContentHash, &it.Result); err != nil {
			return nil, err
		}
		it.IssuedAt = issued.UTC().Format(time.RFC3339)
		out = append(out, it)
	}
	return out, rows.Err()
}

// IssueReviewCertificate snapshots and signs the review's standards result.
// POST /api/v1/security-standards/reviews/:id/certificate   (session only)
func (s *Server) IssueReviewCertificate(c echo.Context) error {
	if method, _ := c.Get(authMethodContextKey).(string); method != authMethodSession {
		return requireSession(c)
	}
	pc := auth.MustGetPermissionContext(c)
	orgID := pc.GetOrgID()
	reviewID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || reviewID <= 0 {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid review id")
	}
	cert, err := securitystandards.IssueCertificate(c.Request().Context(), s.db, orgID, reviewID, pc.GetUserID(),
		func(tx *sql.Tx, cert *securitystandards.Certificate) error {
			if s.auditRecorder == nil {
				return nil
			}
			return s.auditRecorder.RecordTxEcho(c, tx, auditlog.Event{
				OrgID:        orgID,
				Action:       auditlog.ActionReviewCertificateIssue,
				Category:     auditlog.CategoryReview,
				ResourceType: "review",
				ResourceID:   strconv.FormatInt(reviewID, 10),
				Outcome:      auditlog.OutcomeSuccess,
				Severity:     auditlog.SeverityInfo,
				Details:      auditlog.Details("certificate_id", cert.ID, "result", cert.Payload.Result),
			})
		})
	if errors.Is(err, securitystandards.ErrReviewNotFound) {
		return JSONErrorWithEnvelope(c, http.StatusNotFound, "review not found")
	}
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusUnprocessableEntity, err.Error())
	}
	return JSONWithEnvelope(c, http.StatusCreated, map[string]interface{}{"certificate": cert})
}

// GetReviewCertificate returns a certificate as JSON, or as a PDF with ?format=pdf.
// GET /api/v1/security-standards/certificates/:cid
func (s *Server) GetReviewCertificate(c echo.Context) error {
	orgID, ok := auth.GetOrgIDFromContext(c)
	if !ok {
		return JSONErrorWithEnvelope(c, http.StatusUnauthorized, "org context required")
	}
	cert, err := securitystandards.GetCertificate(c.Request().Context(), s.db, orgID, c.Param("cid"))
	if errors.Is(err, securitystandards.ErrReviewNotFound) {
		return JSONErrorWithEnvelope(c, http.StatusNotFound, "certificate not found")
	}
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to load certificate")
	}
	if s.auditRecorder != nil {
		_ = s.auditRecorder.SensitiveRead(c, auditlog.ActionReviewCertificateDownload,
			auditlog.Details("certificate_id", cert.ID, "review_id", cert.ReviewID, "format", c.QueryParam("format")))
	}
	if c.QueryParam("format") == "pdf" {
		verifyURL := c.Scheme() + "://" + c.Request().Host + "/api/v1/certificates/" + cert.ID + "/verify"
		pdfBytes, err := securitystandards.RenderCertificatePDF(cert, verifyURL)
		if err != nil {
			return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to render certificate")
		}
		c.Response().Header().Set("Content-Disposition", `attachment; filename="scan-certificate-`+cert.ID+`.pdf"`)
		return c.Blob(http.StatusOK, "application/pdf", pdfBytes)
	}
	c.Response().Header().Set("Content-Disposition", `attachment; filename="scan-certificate-`+cert.ID+`.json"`)
	return c.JSON(http.StatusOK, cert)
}

// VerifyCertificatePublic lets anyone check a certificate by id. It reveals
// only validity, result and the signed hash - never the repository, code or
// findings, which require an authenticated org session.
// GET /api/v1/certificates/:cid/verify   (public)
func (s *Server) VerifyCertificatePublic(c echo.Context) error {
	ctx := c.Request().Context()
	cert, err := securitystandards.GetCertificate(ctx, s.db, 0, c.Param("cid"))
	if errors.Is(err, securitystandards.ErrReviewNotFound) {
		return c.JSON(http.StatusNotFound, map[string]interface{}{"valid": false, "reason": "certificate not found"})
	}
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "verification failed"})
	}
	keys, err := securitystandards.PublicKeys(ctx, s.db)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "verification failed"})
	}
	res := securitystandards.VerifyCertificate(cert, keys)
	return c.JSON(http.StatusOK, map[string]interface{}{
		"valid":        res.Valid,
		"reason":       res.Reason,
		"result":       cert.Payload.Result,
		"issued_at":    cert.Payload.IssuedAt,
		"content_hash": cert.ContentHash,
		"key_id":       cert.KeyID,
	})
}

// CertificatePublicKeys publishes verification keys so certificates can be
// verified offline: GET /api/v1/certificates/keys   (public)
func (s *Server) CertificatePublicKeys(c echo.Context) error {
	keys, err := securitystandards.PublicKeys(c.Request().Context(), s.db)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to load keys"})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"algorithm": "Ed25519", "keys": keys})
}
