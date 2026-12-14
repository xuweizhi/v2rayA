package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/v2rayA/v2rayA/db/configure"
)

func TestPingBoundAndRevisionDuringImport(t *testing.T) {
	resetConfigDB(t)
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	mustSave(t, err)
	waiting := make(chan struct{}, maxParallelPing*2)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	ready := make(chan struct{})
	resolver := &dns.Server{PacketConn: conn, NotifyStartedFunc: func() { close(ready) }, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		if len(q.Question) > 0 && q.Question[0].Qtype == dns.TypeA {
			waiting <- struct{}{}
			<-release
		}
		_ = w.WriteMsg(new(dns.Msg).SetReply(q))
	})}
	go resolver.ActivateAndServe()
	<-ready
	defer resolver.Shutdown()
	defer unblock()
	sub := &configure.SubscriptionRaw{Address: "https://local.invalid", Extra: configure.SubscriptionExtra{PreferNodeDNS: true, NodeDNS: []string{"udp://" + conn.LocalAddr().String()}}}
	var which []*configure.Which
	for i := range maxParallelPing * 2 {
		sub.Servers = append(sub.Servers, reviewNode(t, fmt.Sprint("ping-", i)))
		which = append(which, &configure.Which{TYPE: configure.SubscriptionServerType, ID: i + 1})
	}
	mustSave(t, configure.AppendSubscriptions([]*configure.SubscriptionRaw{sub}))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := PingContext(ctx, which, time.Second); result <- err }()
	deadline := time.After(1500 * time.Millisecond)
	for range maxParallelPing {
		select {
		case <-waiting:
		case err := <-result:
			t.Fatalf("ping finished while DNS was blocked: %v", err)
		case <-deadline:
			t.Fatal("workers did not start")
		}
	}
	if _, err := PingContext(ctx, which[:1], time.Second); !errors.Is(err, errProbeBusy) {
		t.Fatalf("concurrent ping returned %v", err)
	}
	added := make(chan error, 1)
	go func() {
		_, err := ImportProfile(ImportRequest{URL: "socks5://127.0.0.1:12345#added"})
		added <- err
	}()
	select {
	case err := <-added:
		mustSave(t, err)
	case <-deadline:
		t.Fatal("import blocked on network probes")
	}
	if len(waiting) > 0 {
		t.Fatal("ping exceeded the worker limit")
	}
	unblock()
	if err := <-result; !errors.Is(err, ErrPreviewChanged) {
		t.Fatalf("stale result returned: %v", err)
	}
	cancel()
	if _, err := PingContext(ctx, which, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled probe returned %v", err)
	}
}
