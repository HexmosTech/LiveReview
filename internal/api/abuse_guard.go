package api

import (
	"errors"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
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
