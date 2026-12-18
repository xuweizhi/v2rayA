package configure

import (
	"fmt"
	"math"
	"net"
	"strconv"
	"time"
)

func validUpdateHours(hours int) bool {
	return hours > 0 && int64(hours) <= math.MaxInt64/int64(time.Hour)
}

func (s *Setting) Validate() error {
	if s == nil {
		return fmt.Errorf("missing settings")
	}
	switch s.TransparentRouteOnly {
	case "", TransparentRouteInherit, TransparentRouteOnly, TransparentRouteOverride:
	default:
		return fmt.Errorf("invalid transparent route-only mode")
	}
	if s.GFWListAutoUpdateMode == AutoUpdateAtIntervals && !validUpdateHours(s.GFWListAutoUpdateIntervalHour) {
		return fmt.Errorf("PAC update interval must be a positive, representable number of hours")
	}
	if s.SubscriptionAutoUpdateMode == AutoUpdateAtIntervals && !validUpdateHours(s.SubscriptionAutoUpdateIntervalHour) {
		return fmt.Errorf("subscription update interval must be a positive, representable number of hours")
	}
	_, port, err := net.SplitHostPort(s.DNSListenAddress())
	if err != nil {
		return fmt.Errorf("invalid DNS listener address: %w", err)
	}
	// The service dials and redirects traffic to this same port. An ephemeral
	// listener would leave that destination unknown.
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return fmt.Errorf("invalid DNS listener port %q", port)
	}
	if s.DnsCacheSize < 0 || s.DnsCacheMinTTL < 0 || s.DnsCacheMaxTTL < 0 {
		return fmt.Errorf("DNS cache size and TTLs must be non-negative")
	}
	if s.DnsCacheMaxTTL > 0 && s.DnsCacheMinTTL > s.DnsCacheMaxTTL {
		return fmt.Errorf("DNS cache minimum TTL must not exceed maximum TTL")
	}
	return nil
}

// Old databases may contain invalid intervals. Startup must remain usable so
// the user can correct them; new API writes are rejected by Validate.
func AutoUpdateInterval(hours int) time.Duration {
	if !validUpdateHours(hours) {
		return 24 * time.Hour
	}
	return time.Duration(hours) * time.Hour
}
