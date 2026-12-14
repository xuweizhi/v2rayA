package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/pkg/server/reqCache"
)

func TestImportRetriesSurvivePolling(t *testing.T) {
	setupControllerTestDB(t)
	s := configure.NewSetting()
	s.AutoBackup = false
	if err := configure.SetSetting(s); err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.Use(reqCache.ReqCache)
	r.POST("/import", PostImport)
	r.GET("/touch", GetTouch)
	token := t.TempDir()
	send := func(method, path, id, body, want string) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", token)
		req.Header.Set(common.RequestIdHeader, id)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"code":"`+want+`"`) {
			t.Fatalf("unexpected %s: %s", path, w.Body.String())
		}
	}
	const body = `{"url":"socks5://127.0.0.1:12345#demo"}`
	send("POST", "/import", "first", body, common.SUCCESS)
	for i := range 20 {
		send("GET", "/touch", fmt.Sprint(i), "", common.SUCCESS)
	}
	send("POST", "/import", "first", body, common.SUCCESS)
	send("POST", "/import", "first", strings.Replace(body, "demo", "different", 1), common.FAIL)
	if n := len(configure.GetServers()); n != 1 {
		t.Fatalf("duplicated import after retry: %d", n)
	}
	send("POST", "/import", "intentional", body, common.SUCCESS)
	if n := len(configure.GetServers()); n != 2 {
		t.Fatalf("new import ignored: %d", n)
	}
}
