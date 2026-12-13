package controller

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/touch"
)

func TestNodeRequestsRejectReorderedSubscription(t *testing.T) {
	setupControllerTestDB(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	sub := &configure.SubscriptionRaw{Address: "https://provider.example"}
	for _, name := range []string{"HK-Alpha", "JP-Bravo"} {
		node, err := serverObj.NewFromLink("socks5", "socks5://"+name+".example:1080#"+name)
		check(err)
		sub.Servers = append(sub.Servers, configure.ServerRaw{ServerObj: node})
	}
	check(configure.AppendSubscriptions([]*configure.SubscriptionRaw{sub}))
	old := touch.GenerateTouch().Revision
	sub = configure.GetSubscription(0)
	sub.Servers[0], sub.Servers[1] = sub.Servers[1], sub.Servers[0]
	check(configure.SetSubscription(0, sub))
	check(configure.AddConnect(configure.Which{TYPE: configure.SubscriptionServerType, ID: 1, Outbound: "proxy"}))
	current := touch.GenerateTouch().Revision
	if current == "" || old == "" || old == current {
		t.Fatal("reordering did not change the node list revision")
	}
	r := gin.New()
	r.POST("/connection", PostConnection)
	r.DELETE("/connection", DeleteConnection)
	r.PUT("/outboundConnections", PutOutboundConnections)
	r.DELETE("/touch", DeleteTouch)
	r.GET("/sharingAddress", GetSharingAddress)
	r.GET("/pingLatency", GetPingLatency)
	r.POST("/httpLatency", GetHttpLatency)
	call := func(method, path, body, want string) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var reply struct{ Code, Message string }
		check(json.Unmarshal(w.Body.Bytes(), &reply))
		if reply.Code != want || want == "FAIL" && reply.Message != "preview_changed" {
			t.Fatalf("%s %s returned %+v", method, path, reply)
		}
	}
	const row = `{"id":1,"_type":"subscriptionServer","sub":0,"outbound":"proxy"}`
	request := fmt.Sprintf(`{"revision":%q,`+row[1:], old)
	call("POST", "/connection", request, "FAIL")
	call("DELETE", "/connection", request, "FAIL")
	call("PUT", "/outboundConnections", fmt.Sprintf(`{"revision":%q,"outbound":"proxy","touches":[]}`, old), "FAIL")
	call("DELETE", "/touch", fmt.Sprintf(`{"revision":%q,"touches":[{"id":1,"_type":"subscription"}]}`, old), "FAIL")
	call("GET", "/sharingAddress?touch="+url.QueryEscape(row)+"&revision="+old, "", "FAIL")
	call("GET", "/pingLatency?whiches="+url.QueryEscape("["+row+"]")+"&revision="+old, "", "FAIL")
	call("POST", "/httpLatency", fmt.Sprintf(`{"revision":%q,"whiches":[%s]}`, old, row), "FAIL")
	if configure.GetLenSubscriptions() != 1 || configure.GetConnectedServers().Len() != 1 {
		t.Fatal("stale operation changed the subscription or outbound")
	}
	call("DELETE", "/connection", fmt.Sprintf(`{"revision":%q,`+row[1:], current), "SUCCESS")
	if configure.GetConnectedServers().Len() != 0 {
		t.Fatal("current revision could not remove member")
	}
	// Legacy clients don't submit a revision.
	call("PUT", "/outboundConnections", `{"outbound":"proxy","touches":[`+row+`]}`, "SUCCESS")
	if configure.GetConnectedServers().Len() != 1 {
		t.Fatal("unversioned request was ignored")
	}
}
