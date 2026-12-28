package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	storagegitea "github.com/livereview/storage/providers/gitea"
	"golang.org/x/time/rate"
)

// Protections for the public cloud deployment. Self-hosted installs are left
// alone: they legitimately talk to Git servers on private networks.
func isCloudDeployment() bool { return getEnvBool("LIVEREVIEW_IS_CLOUD", false) }

// cloudRateLimit limits requests per client IP on cloud; elsewhere it does nothing.
func cloudRateLimit(perSecond float64, burst int) echo.MiddlewareFunc {
	if !isCloudDeployment() {
		return func(next echo.HandlerFunc) echo.HandlerFunc { return next }
	}
	return middleware.RateLimiter(middleware.NewRateLimiterMemoryStoreWithConfig(
		middleware.RateLimiterMemoryStoreConfig{Rate: rate.Limit(perSecond), Burst: burst, ExpiresIn: 3 * time.Minute}))
}

var errPrivateTarget = errors.New("that address is not allowed: use a publicly reachable https URL")

// checkOutboundURL stops a caller-supplied URL from reaching this server's own
// or private network services.
func checkOutboundURL(raw string) error {
	if !isCloudDeployment() {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return errPrivateTarget
	}
	ips, err := net.LookupIP(u.Hostname())
	if err != nil || len(ips) == 0 {
		return errPrivateTarget
	}
	local, _ := net.InterfaceAddrs()
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return errPrivateTarget
		}
		for _, a := range local {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
				return errPrivateTarget
			}
		}
	}
	return nil
}

// webhookSignatureMatches reports whether a request carries the connector's
// webhook secret the way GitLab, GitHub or Bitbucket send it.
func webhookSignatureMatches(provider string, header http.Header, body []byte, secret string) bool {
	if strings.HasPrefix(provider, "gitlab") {
		return hmac.Equal([]byte(header.Get("X-Gitlab-Token")), []byte(secret))
	}
	got := header.Get("X-Hub-Signature-256")
	if got == "" {
		got = header.Get("X-Hub-Signature")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal([]byte(got), []byte("sha256="+hex.EncodeToString(mac.Sum(nil))))
}

// logWebhookSignature records whether a signature check would pass. It does not
// reject anything yet: enforce once the logs show real hooks passing.
func (s *Server) logWebhookSignature(connectorID int64, provider string, header http.Header, body []byte) {
	secret, err := storagegitea.NewTokenStore(s.db).GetLatestWebhookSecret(int(connectorID))
	result := "match"
	switch {
	case err != nil || !secret.Valid || secret.String == "":
		result = "no-secret-on-record"
	case !webhookSignatureMatches(provider, header, body, secret.String):
		result = "MISMATCH"
	}
	log.Printf("[SECURITY] webhook signature (log only): connector_id=%d provider=%s result=%s", connectorID, provider, result)
}
