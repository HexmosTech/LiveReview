package securitystandards

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	signingKeyRow = "scan_certificate_signing_key"
	// CertificateSchema versions the payload layout.
	CertificateSchema = "livereview.scan-certificate/v1"
)

// ScopeStatement is embedded in every certificate so its limits are explicit.
const ScopeStatement = "This certificate records the result of an automated, AI-assisted review of the code " +
	"changed in one scan against the listed security standards. It is not an audit, penetration test or " +
	"certification of compliance. Standards marked 'partial' cover only the code-checkable subset of their " +
	"controls, and mappings marked 'derived' are LiveReview-authored because the standard's publisher " +
	"provides no CWE crosswalk. Absence of detected violations does not prove absence of violations."

// CertificatePayload is the signed content.
type CertificatePayload struct {
	Schema         string             `json:"schema"`
	CertificateID  string             `json:"certificate_id"`
	IssuedAt       string             `json:"issued_at"`
	AppVersion     string             `json:"app_version"`
	CatalogVersion string             `json:"catalog_version"`
	Review         CertificateReview  `json:"review"`
	Result         string             `json:"result"`
	Sources        []string           `json:"sources"`
	Standards      []StandardSummary  `json:"standards"`
	Violations     []Violation        `json:"violations"`
	Unmapped       []UnmappedWeakness `json:"unmapped_weaknesses"`
	// FalsePositives are findings a named person dismissed before issuance.
	// omitempty keeps older certificates hashing identically.
	FalsePositives []FalsePositive `json:"false_positives,omitempty"`
	Scope          string          `json:"scope"`
}

// CertificateReview identifies the scanned change.
type CertificateReview struct {
	ID         int64  `json:"id"`
	Repository string `json:"repository"`
	CommitHash string `json:"commit_hash"`
	// Commits lists every commit/range the scan covered (a PR is many
	// commits). omitempty keeps certificates issued before this field hashing
	// identically.
	Commits   []ReviewedCommit `json:"commits,omitempty"`
	PRURL     string           `json:"pr_mr_url"`
	ScannedAt string           `json:"scanned_at"`
}

// Certificate is a stored, signed certificate.
type Certificate struct {
	ID          string             `json:"id"`
	OrgID       int64              `json:"-"`
	ReviewID    int64              `json:"review_id"`
	ContentHash string             `json:"content_hash"`
	Signature   string             `json:"signature"`
	KeyID       string             `json:"key_id"`
	IssuedAt    time.Time          `json:"issued_at"`
	Payload     CertificatePayload `json:"payload"`
}

type signingKey struct {
	KeyID      string `json:"key_id"`
	PrivateKey string `json:"private_key"` // base64 ed25519 private key
	PublicKey  string `json:"public_key"`
	CreatedAt  string `json:"created_at"`
}

// canonicalJSON renders v with sorted keys and no whitespace, so the hash is
// independent of struct order and of JSONB round-trips.
func canonicalJSON(v interface{}) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	// nosemgrep: go-unsafe-deserialization-interface -- encoding/json into interface{} is memory-safe; this only re-sorts keys of our own marshalled payload.
	var generic interface{}
	if err := json.Unmarshal(b, &generic); err != nil {
		return nil, err
	}
	return json.Marshal(generic) // map keys are emitted sorted
}

func hashPayload(p CertificatePayload) (canonical []byte, hexHash string, sum [32]byte, err error) {
	canonical, err = canonicalJSON(p)
	if err != nil {
		return nil, "", sum, err
	}
	sum = sha256.Sum256(canonical)
	return canonical, hex.EncodeToString(sum[:]), sum, nil
}

// loadOrCreateKey returns the active signing key, generating one on first use.
// The private key lives only in the system_settings row (never in env files).
func loadOrCreateKey(ctx context.Context, db *sql.DB) (*signingKey, error) {
	var raw []byte
	err := db.QueryRowContext(ctx, `SELECT data FROM system_settings WHERE name = $1`, signingKeyRow).Scan(&raw)
	if err == nil {
		var k signingKey
		if err := json.Unmarshal(raw, &k); err != nil {
			return nil, err
		}
		return &k, nil
	}
	if err != sql.ErrNoRows {
		return nil, err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	k := signingKey{
		KeyID:      "lrk-" + hex.EncodeToString(pub[:6]),
		PrivateKey: base64.StdEncoding.EncodeToString(priv),
		PublicKey:  base64.StdEncoding.EncodeToString(pub),
		CreatedAt:  time.Now().UTC().Format(time.RFC3339),
	}
	data, _ := json.Marshal(k)
	// DO NOTHING on conflict + re-read handles two issuers racing on first use.
	if _, err := db.ExecContext(ctx, `
		INSERT INTO system_settings (name, data, updated_at) VALUES ($1, $2, now())
		ON CONFLICT (name) DO NOTHING`, signingKeyRow, data); err != nil {
		return nil, err
	}
	if err := db.QueryRowContext(ctx, `SELECT data FROM system_settings WHERE name = $1`, signingKeyRow).Scan(&raw); err != nil {
		return nil, err
	}
	var stored signingKey
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, err
	}
	return &stored, nil
}

// PublicKeys returns the verification keys (key_id -> base64 public key).
func PublicKeys(ctx context.Context, db *sql.DB) (map[string]string, error) {
	out := map[string]string{}
	var raw []byte
	err := db.QueryRowContext(ctx, `SELECT data FROM system_settings WHERE name = $1`, signingKeyRow).Scan(&raw)
	if err == sql.ErrNoRows {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	var k signingKey
	if err := json.Unmarshal(raw, &k); err != nil {
		return nil, err
	}
	out[k.KeyID] = k.PublicKey
	return out, nil
}

// IssueCertificate snapshots the review's standards report, signs it and
// stores it. Reviews that were not checked against any standard cannot be
// certified (there is nothing to attest).
//
// auditTx, when non-nil, runs inside the same transaction as the insert; if it
// fails the certificate is not issued (fail-closed audit logging).
func IssueCertificate(ctx context.Context, db *sql.DB, orgID, reviewID int64, issuedBy int64, auditTx func(tx *sql.Tx, c *Certificate) error) (*Certificate, error) {
	report, err := LoadReviewReport(ctx, db, orgID, reviewID)
	if err != nil {
		return nil, err
	}
	if report.Result == ResultNotChecked {
		return nil, errors.New("review was not checked against any security standard")
	}
	if report.Status != "completed" {
		return nil, fmt.Errorf("review is %q; only completed reviews can be certified", report.Status)
	}
	key, err := loadOrCreateKey(ctx, db)
	if err != nil {
		return nil, err
	}
	rel, err := CurrentRelease(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("no catalog release loaded: %w", err)
	}
	catalogVersion := fmt.Sprintf("%s (release %d, sha256:%s)", rel.Version, rel.ID, rel.SHA256)
	now := time.Now().UTC()
	id := uuid.NewString()
	p := CertificatePayload{
		Schema:         CertificateSchema,
		CertificateID:  id,
		IssuedAt:       now.Format(time.RFC3339),
		AppVersion:     appVersion(),
		CatalogVersion: catalogVersion,
		Review: CertificateReview{ID: report.ReviewID, Repository: report.Repository, CommitHash: report.CommitHash, Commits: report.Commits,
			PRURL: report.PRURL, ScannedAt: report.CheckedAt},
		Result: report.Result, Sources: report.Sources, Standards: report.Standards,
		Violations: report.Violations, Unmapped: report.Unmapped, FalsePositives: report.FalsePositives, Scope: ScopeStatement,
	}
	_, hexHash, sum, err := hashPayload(p)
	if err != nil {
		return nil, err
	}
	privBytes, err := base64.StdEncoding.DecodeString(key.PrivateKey)
	if err != nil {
		return nil, err
	}
	sig := ed25519.Sign(ed25519.PrivateKey(privBytes), sum[:])
	sigB64 := base64.StdEncoding.EncodeToString(sig)

	payloadJSON, _ := json.Marshal(p)
	var by interface{}
	if issuedBy > 0 {
		by = issuedBy
	}
	cert := &Certificate{ID: id, OrgID: orgID, ReviewID: reviewID, ContentHash: hexHash, Signature: sigB64,
		KeyID: key.KeyID, IssuedAt: now, Payload: p}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO scan_certificates (id, org_id, review_id, content_hash, payload, signature, key_id, issued_by, issued_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		id, orgID, reviewID, hexHash, payloadJSON, sigB64, key.KeyID, by, now); err != nil {
		return nil, err
	}
	if auditTx != nil {
		if err := auditTx(tx, cert); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return cert, nil
}

// SetBuildInfo records the build's version and git commit, as stamped into the
// binary by the release scripts (-ldflags -X main.version / main.gitCommit).
// Called once at startup, so certificates name the exact LiveReview build.
func SetBuildInfo(version, commit string) {
	buildVersion, buildCommit = strings.TrimSpace(version), strings.TrimSpace(commit)
}

var buildVersion, buildCommit string

// appVersion describes the running build for a certificate:
//   - release build:        "1.6.0 (a1b2c3d)"
//   - dev build via lrops:  "1.6.0-dev+a1b2c3d"  (previous release + dev + commit)
//   - unstamped go build:   "development (commit a1b2c3d, uncommitted changes)" using the
//     VCS data Go embeds, or just "development" when none is available.
func appVersion() string {
	var vcsRev string
	var vcsModified bool
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, kv := range bi.Settings {
			switch kv.Key {
			case "vcs.revision":
				vcsRev = kv.Value
			case "vcs.modified":
				vcsModified = kv.Value == "true"
			}
		}
	}
	return formatAppVersion(buildVersion, buildCommit, vcsRev, vcsModified)
}

func formatAppVersion(version, commit, vcsRev string, vcsModified bool) string {
	short := func(s string) string {
		if len(s) > 8 {
			return s[:8]
		}
		return s
	}
	if version != "" && version != "development" {
		if commit != "" && commit != "unknown" && !strings.Contains(version, short(commit)) {
			return fmt.Sprintf("%s (%s)", version, short(commit))
		}
		return version
	}
	rev := commit
	if rev == "" || rev == "unknown" {
		rev = vcsRev
	}
	if rev == "" {
		return "development"
	}
	if vcsModified {
		return fmt.Sprintf("development (commit %s, uncommitted changes)", short(rev))
	}
	return fmt.Sprintf("development (commit %s)", short(rev))
}

// GetCertificate loads a certificate. orgID > 0 scopes it to that org;
// orgID == 0 is for public verification only.
func GetCertificate(ctx context.Context, db *sql.DB, orgID int64, id string) (*Certificate, error) {
	var c Certificate
	var payload []byte
	q := `SELECT id, org_id, review_id, content_hash, payload, signature, key_id, issued_at FROM scan_certificates WHERE id = $1`
	args := []interface{}{id}
	if orgID > 0 {
		q += ` AND org_id = $2`
		args = append(args, orgID)
	}
	err := db.QueryRowContext(ctx, q, args...).Scan(&c.ID, &c.OrgID, &c.ReviewID, &c.ContentHash, &payload, &c.Signature, &c.KeyID, &c.IssuedAt)
	if err == sql.ErrNoRows {
		return nil, ErrReviewNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(payload, &c.Payload); err != nil {
		return nil, err
	}
	return &c, nil
}

// VerifyResult describes a verification outcome.
type VerifyResult struct {
	Valid       bool   `json:"valid"`
	Reason      string `json:"reason,omitempty"`
	KeyID       string `json:"key_id"`
	ContentHash string `json:"content_hash"`
}

// VerifyCertificate recomputes the payload hash and checks the signature
// against pubKeys (key_id -> base64 public key). It does not trust the stored
// content_hash: a tampered payload fails even if the row's hash was edited.
func VerifyCertificate(c *Certificate, pubKeys map[string]string) VerifyResult {
	res := VerifyResult{KeyID: c.KeyID}
	_, hexHash, sum, err := hashPayload(c.Payload)
	if err != nil {
		res.Reason = "payload could not be canonicalized"
		return res
	}
	res.ContentHash = hexHash
	if hexHash != c.ContentHash {
		res.Reason = "content hash mismatch: payload was altered"
		return res
	}
	pubB64, ok := pubKeys[c.KeyID]
	if !ok {
		res.Reason = "unknown signing key"
		return res
	}
	pub, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		res.Reason = "invalid public key"
		return res
	}
	sig, err := base64.StdEncoding.DecodeString(c.Signature)
	if err != nil || !ed25519.Verify(ed25519.PublicKey(pub), sum[:], sig) {
		res.Reason = "signature invalid"
		return res
	}
	res.Valid = true
	return res
}
