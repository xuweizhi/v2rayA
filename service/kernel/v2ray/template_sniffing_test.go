package v2ray

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/coreObj"
)

func sniffingInbounds(t *testing.T, s *configure.Setting) []coreObj.Inbound {
	t.Helper()
	var tmpl Template
	if err := json.Unmarshal([]byte(TemplateJson), &tmpl); err != nil {
		t.Fatal(err)
	}
	tmpl.Setting = s
	if err := tmpl.setInbound(s); err != nil {
		t.Fatal(err)
	}
	tmpl.setDualStack()
	return tmpl.Inbounds
}

func TestDisableTransparentSniffing(t *testing.T) {
	env := isolatedNodeDB(t)
	env.Lite = false
	s := configure.NewSetting()
	s.Transparent = configure.TransparentProxy
	s.InboundSniffing = configure.InboundSniffingDisable
	s.RouteOnly = true
	for _, mode := range []configure.TransparentType{configure.TransparentRedirect, configure.TransparentTproxy, configure.TransparentTun, configure.TransparentSystemProxy} {
		s.TransparentType = mode
		for _, in := range sniffingInbounds(t, s) {
			if !reflect.DeepEqual(in.Sniffing, coreObj.Sniffing{}) {
				t.Errorf("mode %s tag %s: disabled sniffing = %+v", mode, in.Tag, in.Sniffing)
			}
		}
	}
}

func TestTransparentSniffingOverrides(t *testing.T) {
	env := isolatedNodeDB(t)
	env.Lite = false
	original := isIPv6Supported
	isIPv6Supported = func() bool { return true }
	t.Cleanup(func() { isIPv6Supported = original })
	if err := configure.SetDomainsExcluded("ignore.example\n"); err != nil {
		t.Fatal(err)
	}
	if err := configure.SetCustomInbounds([]configure.CustomInbound{{Tag: "custom", Port: 19109, Protocol: "http"}}); err != nil {
		t.Fatal(err)
	}
	s := configure.NewSetting()
	s.Transparent = configure.TransparentProxy
	for _, mode := range []configure.TransparentType{configure.TransparentRedirect, configure.TransparentTproxy, configure.TransparentTun, configure.TransparentSystemProxy} {
		s.TransparentType = mode
		for _, shared := range []bool{true, false} {
			s.PortSharing = shared
			for _, tc := range []struct {
				choice           configure.TransparentRouteMode
				global, expected bool
			}{{configure.TransparentRouteOnly, false, true}, {configure.TransparentRouteOverride, true, false}, {configure.TransparentRouteInherit, true, true}, {configure.TransparentRouteInherit, false, false}} {
				s.RouteOnly = tc.global
				s.TransparentRouteOnly = tc.choice
				for _, sniff := range []configure.InboundSniffing{configure.InboundSniffingHttpTLS, configure.InboundSniffingHttpTlsQuic, configure.InboundSniffingDisable} {
					s.InboundSniffing = sniff
					count := 0
					for _, in := range sniffingInbounds(t, s) {
						target := tc.global
						if strings.HasPrefix(in.Tag, "transparent") {
							count++
							if mode != configure.TransparentSystemProxy {
								target = tc.expected
							}
						}
						want := coreObj.Sniffing{}
						if sniff != configure.InboundSniffingDisable {
							want = coreObj.Sniffing{Enabled: true, RouteOnly: target, DestOverride: strings.Split(string(sniff), ","), DomainsExcluded: []string{"ignore.example"}}
						}
						if !reflect.DeepEqual(in.Sniffing, want) {
							t.Fatalf("mode=%s shared=%v %s %s: got %+v want %+v", mode, shared, in.Tag, tc.choice, in.Sniffing, want)
						}
					}
					if count == 0 {
						t.Fatalf("%s: no transparent inbound", mode)
					}
				}
			}
		}
	}
}
