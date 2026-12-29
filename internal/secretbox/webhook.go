package secretbox

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
)

// domainWebhookSecrets separates webhook secrets from the column encryption key.
const domainWebhookSecrets = "livereview-webhook-secrets-v1"

// LegacyWebhookSecret is what every webhook was installed with before secrets were
// per connector. It is public, so it only counts for hooks not yet rotated.
const LegacyWebhookSecret = "super-secret-string"

// WebhookSecret is the secret a connector's webhooks sign with. It is derived from
// ENCRYPTION_KEY, so it needs no storage or configuration, and knowing one
// connector's secret reveals neither the key nor another connector's secret.
func WebhookSecret(connectorID int64) (string, error) {
	box, err := defaultInstance()
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, box.webhookKey)
	mac.Write([]byte(strconv.FormatInt(connectorID, 10)))
	return hex.EncodeToString(mac.Sum(nil)), nil
}
