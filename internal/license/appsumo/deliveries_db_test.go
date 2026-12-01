package appsumo

import (
	"errors"
	"testing"
	"time"
)

// Rejected and failed requests are kept, the body is stored as received (made safe for a text column), a
// malformed key is dropped instead of failing the insert, and old rows are removed.
func TestRecordDeliveryKeepsRejectedAndFailedRequests(t *testing.T) {
	f := newFixture(t)
	s := svc(f.db, nil)
	key := f.key()
	tag := "dlv-test-" + key

	test := true
	s.RecordDelivery(DeliveryRecord{
		Kind: DeliveryKindWebhook, HTTPStatus: 500, Result: "processing_failed", Err: errors.New("boom"),
		LicenseKey: key, Event: "activate", Test: &test, RawBody: []byte(`{"license_key":"` + key + `"}` + "\x00"),
		Details: map[string]interface{}{"tag": tag},
	})
	s.RecordDelivery(DeliveryRecord{
		Kind: DeliveryKindWebhook, HTTPStatus: 401, Result: "invalid_signature",
		LicenseKey: "not-a-uuid", RawBody: []byte("{bad\xff"), Details: map[string]interface{}{"tag": tag},
	})
	t.Cleanup(func() { _, _ = f.db.Exec(`DELETE FROM appsumo_deliveries WHERE details->>'tag' = $1`, tag) })

	var status int
	var result, errMsg, body string
	if err := f.db.QueryRow(`SELECT http_status, result, error_message, raw_body FROM appsumo_deliveries WHERE license_key = $1`, key).
		Scan(&status, &result, &errMsg, &body); err != nil {
		t.Fatalf("read failed delivery: %v", err)
	}
	if status != 500 || result != "processing_failed" || errMsg != "boom" || body != `{"license_key":"`+key+`"}` {
		t.Fatalf("failed delivery = %d %q %q %q", status, result, errMsg, body)
	}
	var rejected int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM appsumo_deliveries WHERE details->>'tag' = $1 AND result = 'invalid_signature' AND license_key IS NULL`, tag).
		Scan(&rejected); err != nil || rejected != 1 {
		t.Fatalf("rejected delivery rows = %d (err %v), want 1", rejected, err)
	}

	// Rows past the retention window are removed on the next purge.
	if _, err := f.db.Exec(`UPDATE appsumo_deliveries SET received_at = NOW() - INTERVAL '91 days' WHERE license_key = $1`, key); err != nil {
		t.Fatal(err)
	}
	deliveryPurgeMu.Lock()
	deliveryLastPurge = time.Time{}
	deliveryPurgeMu.Unlock()
	s.RecordDelivery(DeliveryRecord{Kind: DeliveryKindOAuth, HTTPStatus: 302, Result: "token_issued", Details: map[string]interface{}{"tag": tag}})
	var old int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM appsumo_deliveries WHERE license_key = $1`, key).Scan(&old); err != nil || old != 0 {
		t.Fatalf("old rows left = %d (err %v), want 0", old, err)
	}
}
