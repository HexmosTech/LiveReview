package securitystandards

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"testing"
)

func signedCert(t *testing.T) (*Certificate, map[string]string) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	p := CertificatePayload{
		Schema: CertificateSchema, CertificateID: "id-1", Result: ResultViolations, Scope: ScopeStatement,
		Violations: []Violation{{StandardSlug: "owasp-top10-2021", ControlRef: "A03:2021", CWE: 89, FilePath: "a.go", Line: 3}},
	}
	_, h, sum, err := hashPayload(p)
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, sum[:])
	c := &Certificate{ID: "id-1", ContentHash: h, KeyID: "k1", Payload: p, Signature: base64.StdEncoding.EncodeToString(sig)}
	return c, map[string]string{"k1": base64.StdEncoding.EncodeToString(pub)}
}

func TestVerifyCertificate(t *testing.T) {
	c, keys := signedCert(t)
	if r := VerifyCertificate(c, keys); !r.Valid {
		t.Fatalf("valid cert rejected: %s", r.Reason)
	}

	// Tamper with the payload (hide the violation) - must fail.
	c2, _ := signedCert(t)
	_ = c2
	c.Payload.Violations = nil
	c.Payload.Result = ResultNoViolations
	if r := VerifyCertificate(c, keys); r.Valid {
		t.Fatal("tampered payload accepted")
	}
}

func TestVerifyDetectsRehashedTamper(t *testing.T) {
	c, keys := signedCert(t)
	c.Payload.Result = ResultNoViolations
	c.Payload.Violations = nil
	// Attacker also recomputes the content hash: signature must still fail.
	canon, _ := canonicalJSON(c.Payload)
	sum := sha256.Sum256(canon)
	c.ContentHash = hex.EncodeToString(sum[:])
	if r := VerifyCertificate(c, keys); r.Valid || r.Reason != "signature invalid" {
		t.Fatalf("expected signature invalid, got %+v", r)
	}
}

func TestVerifyUnknownKey(t *testing.T) {
	c, _ := signedCert(t)
	if r := VerifyCertificate(c, map[string]string{}); r.Valid {
		t.Fatal("unknown key accepted")
	}
}

func TestCanonicalJSONStable(t *testing.T) {
	a, _ := canonicalJSON(map[string]interface{}{"b": 1, "a": []int{2, 1}})
	b, _ := canonicalJSON(map[string]interface{}{"a": []int{2, 1}, "b": 1})
	if string(a) != string(b) || string(a) != `{"a":[2,1],"b":1}` {
		t.Fatalf("not canonical: %s vs %s", a, b)
	}
}

func TestRenderCertificatePDF(t *testing.T) {
	c, _ := signedCert(t)
	c.Payload.Standards = []StandardSummary{{CheckedStandard: CheckedStandard{Name: "OWASP Top 10", Version: "2021"}, Coverage: "full", Violations: 1}}
	b, err := RenderCertificatePDF(c, "https://lr.example/verify/id-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 1000 || string(b[:4]) != "%PDF" {
		t.Fatalf("not a pdf (%d bytes)", len(b))
	}
}
