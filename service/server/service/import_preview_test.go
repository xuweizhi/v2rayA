package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/coreObj"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

const mixedOutbounds = `{
  "inbounds":[{"listen":"0.0.0.0","port":1234}],
  "script":"ignored","dns":{"servers":["dummy.invalid"]},
  "outbounds":[
    {"protocol":"socks","tag":"X #1","settings":{"servers":[{"address":"a.invalid","port":1080}]}},
    {"protocol":"socks","tag":"X #2","settings":{"servers":[{"address":"2001:db8::1","port":8888,"users":[{"user":"u+@:%","pass":"p@ss:#/空 格%21"}]}]}},
    {"protocol":"shadowsocks","tag":"X #3","settings":{"servers":[{"address":"ss.invalid","port":1024,"method":"aes-256-gcm","password":"p@ss:#/空 格%21"}]}},
    {"protocol":"freedom","tag":"skip"},
    {"type":"socks","tag":"S #1","version":"5","server":"a.invalid","server_port":1080},
    {"type":"socks","tag":"S #2","server":"2001:db8::1","server_port":8888,"username":"u+@:%","password":"p@ss:#/空 格%21"},
    {"type":"shadowsocks","tag":"S #3","server":"2001:db8::1","server_port":1024,"method":"chacha20-ietf-poly1305","password":"p@ss:#/空 格%21"},
    {"type":"selector","tag":"skip","outbounds":["S #3"]},
    {"protocol":"socks","tag":"flat","settings":{"address":"flat.invalid","port":1080,"user":"alice","pass":"secret"}},
    {"protocol":"shadowsocks","tag":"flat ss","settings":{"address":"flat.invalid","port":1080,"method":"aes-128-gcm","password":"secret"}}
  ]
}`

func outboundRequest(raw string) ImportRequest {
	return ImportRequest{Format: OutboundJSONFormat, Content: true, URL: raw}
}

func TestJSONOutboundRoundTrip(t *testing.T) {
	resetReviewDB(t)
	req := outboundRequest(mixedOutbounds)
	p, err := PreviewImport(req)
	if err != nil || len(p.Items) != 10 || p.Revision == "" {
		t.Fatalf("%+v %v", p, err)
	}
	if configure.GetLenServers() != 0 || v2ray.ProcessManager.Running() {
		t.Fatal("preview mutated runtime")
	}
	raw, err := json.Marshal(p)
	if err != nil || strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "p@ss") || strings.Contains(string(raw), "2001:") || strings.Contains(string(raw), "invalid\"") {
		t.Fatal("exposed node information")
	}
	for i, item := range p.Items {
		want := i != 3 && i != 7
		if item.Index != i+1 || item.Importable != want || item.Importable != (item.Reason == "") {
			t.Errorf("unexpected item %+v", item)
		}
		if want && item.Protocol == "socks" && (item.Warning == nil || item.Warning.Code != "plainTransport") {
			t.Errorf("missing warning %+v", item)
		}
	}
	req.SelectedIndexes = []int{10, 9, 7, 6, 5, 3, 2, 1}
	req.Revision = p.Revision
	report, err := ImportProfile(req)
	if err != nil || report.Imported != 8 || len(report.Warnings) != 5 || report.Warnings[3].Index != 6 {
		t.Fatalf("%+v %v", report, err)
	}
	rows := configure.GetServers()
	if len(rows) != 8 || rows[0].ServerObj.GetName() != "X #1" || rows[7].ServerObj.GetName() != "flat ss" {
		t.Fatal("order or count lost")
	}
	for i, row := range rows {
		w := &configure.Which{TYPE: configure.ServerType, ID: i + 1}
		link := row.ServerObj.ExportToURL()
		if _, err = ImportProfile(ImportRequest{URL: link, Content: true, Which: w}); err != nil {
			t.Fatalf("edit %d: %v", i, err)
		}
		edited := configure.GetServers()[i]
		if !reflect.DeepEqual(row.ServerObj, edited.ServerObj) {
			t.Fatalf("edit lost fields on %d", i)
		}
		parsed, err := serverObj.NewNativeFromLink(edited.ServerObj.GetProtocol(), edited.ServerObj.ExportToURL())
		if err != nil || !reflect.DeepEqual(parsed, row.ServerObj) {
			t.Fatalf("export lost fields on %d", i)
		}
		config, err := offlineOutbound(parsed, configure.GetSettingNotNil())
		if err != nil {
			t.Fatal(err)
		}
		servers := config.CoreOutbound.Settings.Servers.([]coreObj.Server)
		if len(servers) != 1 || servers[0].Address != row.ServerObj.GetHostname() || servers[0].Port != row.ServerObj.GetPort() {
			t.Fatal("wrong endpoint")
		}
		s := servers[0]
		switch i {
		case 0, 3:
			if len(s.Users) != 0 {
				t.Fatal("unexpected users")
			}
		case 1, 4:
			if s.Address != "2001:db8::1" || s.Port != 8888 || len(s.Users) != 1 || s.Users[0].User != "u+@:%" || s.Users[0].Pass != "p@ss:#/空 格%21" {
				t.Fatal("SOCKS auth lost")
			}
		case 2, 5:
			if s.Password != "p@ss:#/空 格%21" || s.Method != map[int]string{2: "aes-256-gcm", 5: "chacha20-ietf-poly1305"}[i] {
				t.Fatal("SS fields lost")
			}
		case 6:
			if len(s.Users) != 1 || s.Users[0].User != "alice" || s.Users[0].Pass != "secret" {
				t.Fatal("flat SOCKS auth lost")
			}
		case 7:
			if s.Method != "aes-128-gcm" || s.Password != "secret" {
				t.Fatal("flat SS auth lost")
			}
		}
	}
}

func TestJSONPreviewStrictMode(t *testing.T) {
	resetReviewDB(t)
	if _, err := parseProfile(mixedOutbounds); err == nil {
		t.Fatal("accepted a full JSON profile for subscriptions")
	}
	if _, err := ImportProfile(ImportRequest{URL: mixedOutbounds, Content: true}); err == nil {
		t.Fatal("implicit import")
	}
	for _, req := range []ImportRequest{
		{Format: OutboundJSONFormat, URL: "https://provider.invalid"},
		{Content: true, URL: mixedOutbounds},
		{Format: OutboundJSONFormat, Content: true, URL: mixedOutbounds, Which: &configure.Which{ID: 1}},
	} {
		if _, err := PreviewImport(req); !errors.Is(err, errJSONMode) {
			t.Error("mode bypassed")
		}
	}
	for _, s := range []string{
		"null", "[]", `{"outbounds":[]}`, mixedOutbounds + "{}",
		`{"outbounds":[{"tag":"a","\u0074ag":"b"}]}`,
		`{"outbounds":[1],"outbounds":[2]}`, `{"outbounds":false}`,
		strings.Repeat("[", maxOutboundDepth+1) + strings.Repeat("]", maxOutboundDepth+1),
		`{"outbounds":[` + strings.Repeat("1,", maxOutboundEntries) + "1]}",
		strings.Repeat(" ", MaxOutboundJSON+1),
	} {
		if _, err := PreviewImport(outboundRequest(s)); err == nil {
			t.Error("invalid document accepted")
		}
	}
	if configure.GetLenServers() != 0 {
		t.Fatal("preview wrote rows")
	}
}

func TestJSONPreviewSkipsLossyEntries(t *testing.T) {
	resetReviewDB(t)
	req := outboundRequest(`{"outbounds":[
      {"protocol":"socks","settings":{"servers":[{"address":"a","port":1},{"address":"b","port":2}]}},
      {"protocol":"socks","settings":{"servers":[{"address":"a","port":1,"users":[{},{}]}]}},
      {"protocol":"socks","settings":{"address":"a","port":1,"user":"u"}},
      {"protocol":"socks","settings":{"address":"a","port":1},"streamSettings":{}},
      {"protocol":"shadowsocks","settings":{"address":"a","port":1,"method":"unknown","password":"p"}},
      {"type":"shadowsocks","server":"a","server_port":1,"method":"unsupported","password":"p"},
      {"type":"shadowsocks","server":"a","server_port":1,"method":"aes-256-gcm","password":"p","plugin":"x"},
      {"type":"socks","server":"a","server_port":1,"detour":"a"},
      {"type":"socks","server":"a","server_port":1,"version":"4a"},
      {"type":"socks","server":"a","server_port":"1"},
      {"type":"socks","server":"a","server_port":65536},
      {"type":"socks","server":"user@a","server_port":80},
      {"type":"socks","server":"a","server_port":80,"password":"no-user"},
      {"type":"socks","server":"a","server_port":80,"username":"x","password":null},
      {"type":"socks","server":"a","server_port":80,"tls":{"enabled":true}},
      {"type":"direct"},{"type":"block"},{"type":"dns"},{"protocol":"blackhole"},{"type":"selector"},
      {"type":"socks","protocol":"socks"},false,{}
    ]}`)
	want := strings.Fields("multiple auth auth options cipher cipher options options version endpoint endpoint endpoint auth auth options unsupported unsupported unsupported unsupported unsupported invalid invalid invalid")
	p, err := PreviewImport(req)
	if err != nil || len(p.Items) != len(want) {
		t.Fatal(err, len(p.Items))
	}
	for i, item := range p.Items {
		if item.Importable || item.Reason != want[i] {
			t.Errorf("%+v want %v", item, want[i])
		}
	}
	req.SelectedIndexes, req.Revision = []int{1}, p.Revision
	if _, err = ImportProfile(req); !errors.Is(err, errJSONSelection) || configure.GetLenServers() != 0 {
		t.Fatal("invalid batch wrote rows")
	}
}

func TestJSONImportAtomicSelection(t *testing.T) {
	resetReviewDB(t)
	req := outboundRequest(mixedOutbounds)
	p, err := PreviewImport(req)
	if err != nil {
		t.Fatal(err)
	}
	req.Revision = p.Revision
	for _, indices := range [][]int{nil, {}, {0}, {-1}, {1, 4}, {1, 99}, {2, 2}} {
		req.SelectedIndexes = indices
		if _, err = ImportProfile(req); !errors.Is(err, errJSONSelection) {
			t.Fatal(indices, err)
		}
	}
	req.SelectedIndexes = []int{1, 3}
	changed := req
	changed.URL = strings.ReplaceAll(req.URL, "secret", "changed")
	if _, err = ImportProfile(changed); !errors.Is(err, errJSONExpired) {
		t.Fatal("modified preview accepted")
	}
	expired, _, err := convertJSONOutbounds(req, time.Now().Add(-2*previewLifetime).Unix())
	if err != nil {
		t.Fatal(err)
	}
	changed = req
	changed.Revision = expired.Revision
	if _, err = ImportProfile(changed); !errors.Is(err, errJSONExpired) {
		t.Fatal("expired preview accepted")
	}
	if configure.GetLenServers() != 0 {
		t.Fatal("invalid selections wrote rows")
	}
	sql := db.GetDB()
	if _, err = sql.Exec(`CREATE TRIGGER fail_json_batch BEFORE INSERT ON servers WHEN NEW.sort=1 BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	defer sql.Exec("DROP TRIGGER IF EXISTS fail_json_batch")
	if _, err = ImportProfile(req); !errors.Is(err, errJSONStore) || configure.GetLenServers() != 0 {
		t.Fatal("partial write", err)
	}
	if _, err = sql.Exec("DROP TRIGGER fail_json_batch"); err != nil {
		t.Fatal(err)
	}
	report, err := ImportProfile(req)
	if err != nil || report.Imported != 2 || configure.GetLenServers() != 2 || configure.GetServers()[1].ServerObj.GetName() != "X #3" {
		t.Fatal(report, err)
	}
}

func TestJSONPreviewWithRealCore(t *testing.T) {
	bin := os.Getenv("V2RAYA_TEST_CORE")
	if bin == "" {
		t.Skip("requires a matching core")
	}
	resetReviewDB(t)
	env := conf.GetEnvironmentConfig()
	old := *env
	defer func() { *env = old }()
	env.Lite, env.CoreStartupTimeout, env.V2rayBin, env.V2rayAssetsDirectory = true, 5, bin, t.TempDir()
	req := outboundRequest(mixedOutbounds)
	p, err := PreviewImport(req)
	if err != nil {
		t.Fatal(err)
	}
	req.Revision = p.Revision
	req.SelectedIndexes = []int{1, 2, 3, 5, 6, 7, 9, 10}
	if _, err = ImportProfile(req); err != nil {
		t.Fatal(err)
	}
	nodes := make([]v2ray.ProbeNode, 0)
	for i, row := range configure.GetServers() {
		nodes = append(nodes, v2ray.ProbeNode{Index: i, Node: row.ServerObj})
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	if err = v2ray.RunProbeBatch(ctx, configure.GetSettingNotNil(), nodes, func(context.Context, v2ray.ProbeNode) {}); err != nil {
		t.Fatal(err)
	}
	for i, node := range nodes {
		if node.Error != "" || node.Port == "" {
			t.Fatalf("core rejected node %d: %s", i, node.Error)
		}
	}
}
