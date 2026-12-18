package v2ray

import (
	"testing"

	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
)

func TestPublicationWaitsForRetiringChild(t *testing.T) {
	p := &Process{done: make(chan struct{})}
	m := &CoreProcessManager{p: p}
	old := m.RuntimeSnapshot()
	if m.StateSince(old) != "unchanged" {
		t.Fatal("lost the original running process")
	}
	m.p, m.retiring = nil, p
	if m.StateSince(old) != "unknown" {
		t.Fatal("reported stopped before child exit")
	}
	close(p.done)
	if m.failedActivationState(old) != "stopped" {
		t.Fatal("did not recognize confirmed exit")
	}
}

func TestCoreSelectionReuseRequiresUnambiguousStaticGroups(t *testing.T) {
	isolatedNodeDB(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(configure.InitDefaultOutbound())
	check(configure.AddOutbound("backup"))
	settings := configure.NewSetting()
	settings.RulePortMode = configure.RoutingAMode
	check(configure.SetSetting(settings))
	route := "default: proxy"
	check(configure.SetRoutingA(&route))
	parse := func(name string) *serverObj.V2Ray {
		t.Helper()
		node, err := serverObj.NewFromLink("vless", "vless://00000000-0000-4000-8000-000000000001@a.invalid:443?encryption=none&type=tcp#"+name)
		check(err)
		return node.(*serverObj.V2Ray)
	}
	v := parse("first")
	ss := &serverObj.Shadowsocks{Name: "second", Server: "b.invalid", Port: 1234, Backend: "v2ray", Password: "test"}
	nodes := configure.NodeSnapshot{Subscriptions: []configure.SubscriptionRaw{{
		Servers: []configure.ServerRaw{{ServerObj: v}, {ServerObj: ss}},
	}}}
	first := &configure.Which{TYPE: configure.SubscriptionServerType, ID: 1, Outbound: "proxy"}
	second := &configure.Which{TYPE: configure.SubscriptionServerType, ID: 2, Outbound: "proxy"}
	other := &configure.Which{TYPE: configure.SubscriptionServerType, ID: 2, Outbound: "backup"}
	read := func(members ...*configure.Which) *CoreSelection {
		t.Helper()
		s, err := ReadCoreSelection(configure.NewWhiches(members), nodes, "proxy")
		check(err)
		return s
	}
	original := read(first, other)
	running, err := original.Template()
	check(err)
	defer running.Close()
	v = parse("renamed")
	nodes.Subscriptions[0].Servers[0].ServerObj = v
	renamed := read(first, other)
	if !renamed.MatchesRunning(running) || original.SameInput(renamed) {
		t.Fatal("label changes must invalidate a pending preflight but may retain an existing route")
	}
	reject := func(reason string) {
		t.Helper()
		candidate := read(first, other)
		if candidate.SameInput(renamed) || candidate.MatchesRunning(running) {
			t.Fatalf("%s: changed input reused", reason)
		}
	}
	initialID := v.ID
	v.ID = "00000000-0000-4000-8000-000000000002"
	reject("UUID")
	v.ID = initialID
	v.Net, v.Path = "ws", "/path"
	reject("transport")
	v.Net, v.Path = "tcp", ""
	initialTLS, initialSNI := v.TLS, v.SNI
	v.TLS = "tls"
	reject("TLS")
	v.TLS, v.SNI = initialTLS, "other.invalid"
	reject("SNI")
	v.SNI = initialSNI
	ss.Password = "different"
	reject("credential")
	ss.Password, ss.Backend = "test", "daeuniverse"
	reject("backend")
	ss.Backend = "v2ray"
	nodes.Subscriptions[0].Extra = configure.SubscriptionExtra{PreferNodeDNS: true, NodeDNS: []string{"udp://127.0.0.2"}}
	reject("node DNS")
	nodes.Subscriptions[0].Extra = configure.SubscriptionExtra{}
	if !renamed.SameInput(read(first, other)) {
		t.Fatal("restored inputs unexpectedly differ")
	}
	if read(first, second).simple || read(first, second).SameInput(read(second, first)) {
		t.Fatal("lost multi-member ordering")
	}
	other.ID = 1
	if read(first, other).simple {
		t.Fatal("same node in two groups treated as unambiguous")
	}
	other.ID = 2
	group := configure.GetOutboundSetting("proxy")
	group.MemberRule = &configure.OutboundMemberRule{Mode: "keyword", Pattern: "renamed", SubscriptionIDs: []int64{1}}
	check(configure.SetOutboundSetting("proxy", group))
	if read(first, other).simple {
		t.Fatal("dynamic membership allowed label-only reuse")
	}
	group.MemberRule, group.PreProxy = nil, "backup"
	check(configure.SetOutboundSetting("proxy", group))
	if read(first, other).simple {
		t.Fatal("pre-proxy allowed label-only reuse")
	}
	route = "default: direct"
	check(configure.SetRoutingA(&route))
	if renamed.MatchesRunning(running) {
		t.Fatal("pending routing changes ignored")
	}
}
