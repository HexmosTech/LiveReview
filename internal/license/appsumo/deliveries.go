package appsumo

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	storageappsumo "github.com/livereview/storage/appsumo"
)

// Debug log of AppSumo requests (appsumo_deliveries). Writing it never fails or slows the request it describes:
// errors are logged and dropped, and it runs on its own short context so a cancelled request is still recorded.

const (
	DeliveryKindWebhook = "webhook"
	DeliveryKindOAuth   = "oauth"

	deliveryRetention     = 90 * 24 * time.Hour
	deliveryPurgeInterval = time.Hour
	deliveryMaxErrorLen   = 2000
)

var (
	deliveryPurgeMu   sync.Mutex
	deliveryLastPurge time.Time
)

// DeliveryRecord describes one AppSumo request for the debug log.
type DeliveryRecord struct {
	Kind       string
	HTTPStatus int
	Result     string
	Err        error
	LicenseKey string
	Event      string
	Test       *bool
	RawBody    []byte
	Details    map[string]interface{} // never the signature, OAuth code or redemption token
}

// RecordDelivery saves one AppSumo request to appsumo_deliveries and, at most once an hour, removes rows older
// than 90 days.
func (s *Service) RecordDelivery(d DeliveryRecord) {
	if s == nil || s.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	row := storageappsumo.Delivery{
		Kind: d.Kind, HTTPStatus: d.HTTPStatus, Result: d.Result, Event: d.Event, Test: d.Test,
		RawBody: cleanText(string(d.RawBody)),
	}
	if d.Err != nil {
		row.ErrorMessage = truncate(cleanText(d.Err.Error()), deliveryMaxErrorLen)
	}
	if key := strings.TrimSpace(d.LicenseKey); looksLikeUUID(key) {
		row.LicenseKey = key
	}
	if len(d.Details) > 0 {
		if b, err := json.Marshal(d.Details); err == nil {
			row.DetailsJSON = b
		}
	}
	if err := s.store.InsertDelivery(ctx, row); err != nil {
		log.Printf("[WARN] [AppSumo] could not record %s delivery: %v", d.Kind, err)
	}
	s.purgeOldDeliveries(ctx)
}

func (s *Service) purgeOldDeliveries(ctx context.Context) {
	now := s.now()
	deliveryPurgeMu.Lock()
	due := now.Sub(deliveryLastPurge) >= deliveryPurgeInterval
	if due {
		deliveryLastPurge = now
	}
	deliveryPurgeMu.Unlock()
	if !due {
		return
	}
	if _, err := s.store.DeleteDeliveriesBefore(ctx, now.Add(-deliveryRetention)); err != nil {
		log.Printf("[WARN] [AppSumo] could not remove old delivery log rows: %v", err)
	}
}

// cleanText makes s safe for a Postgres text column: valid UTF-8 and no NUL bytes.
func cleanText(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	return strings.ReplaceAll(s, "\x00", "")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

// looksLikeUUID keeps the uuid column insert from failing on a malformed key in an unverified body.
func looksLikeUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return false
			}
		}
	}
	return true
}
