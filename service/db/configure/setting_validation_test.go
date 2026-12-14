package configure

import (
	"math"
	"testing"
	"time"
)

func TestAutoUpdateIntervals(t *testing.T) {
	for _, hours := range []int{0, -1, int(math.MaxInt64/int64(time.Hour)) + 1} {
		s := NewSetting()
		s.SubscriptionAutoUpdateMode = AutoUpdateAtIntervals
		s.SubscriptionAutoUpdateIntervalHour = hours
		if s.Validate() == nil {
			t.Fatalf("accepted interval %d", hours)
		}
		if AutoUpdateInterval(hours) <= 0 {
			t.Fatal("startup would panic on invalid stored interval")
		}
	}
	s := NewSetting()
	s.SubscriptionAutoUpdateMode = AutoUpdateAtIntervals
	s.SubscriptionAutoUpdateIntervalHour = 12
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if AutoUpdateInterval(12) != 12*time.Hour {
		t.Fatal("incorrect interval")
	}
}

func TestValidateDNSSettingsBeforeSaving(t *testing.T) {
	for _, addr := range []string{"invalid", "127.0.0.1:0", "127.0.0.1:65536", "localhost:abc"} {
		s := NewSetting()
		s.DnsListenAddr = addr
		if s.Validate() == nil {
			t.Errorf("accepted invalid listener %q", addr)
		}
	}
	for _, addr := range []string{"", ":5353", "[::1]:5353", "0.0.0.0:5353"} {
		s := NewSetting()
		s.DnsListenAddr = addr
		if err := s.Validate(); err != nil {
			t.Errorf("valid listener %q: %v", addr, err)
		}
	}
	s := NewSetting()
	s.DnsCacheMinTTL = s.DnsCacheMaxTTL + 1
	if s.Validate() == nil {
		t.Error("accepted reversed DNS cache TTL range")
	}
	s = NewSetting()
	s.DnsCacheSize = -1
	if s.Validate() == nil {
		t.Error("accepted negative DNS cache size")
	}
}
