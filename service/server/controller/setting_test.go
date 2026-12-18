package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/server/service"
)

func TestSettingsPoliciesHTTP(t *testing.T) {
	setupControllerTestDB(t)
	env := conf.GetEnvironmentConfig()
	previous := *env
	t.Cleanup(func() { *env = previous })
	env.Lite = true
	env.V2rayAssetsDirectory = t.TempDir()
	s := service.GetSetting()
	s.AutoBackup = false
	if err := configure.SetSetting(s); err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.GET("/setting", GetSetting)
	r.PUT("/setting", PutSetting)
	r.PATCH("/setting", PutSetting)
	r.POST("/setting", func(ctx *gin.Context) { settingSaveError(ctx, v2ray.ErrResolverRecovery) })
	send := func(method string, body []byte, want string) map[string]json.RawMessage {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/setting", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		var response struct {
			Code string
			Data map[string]json.RawMessage
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != http.StatusOK || response.Code != want {
			t.Fatalf("%s %d: %s", method, w.Code, w.Body.String())
		}
		return response.Data
	}
	get := func() map[string]json.RawMessage {
		t.Helper()
		data := send(http.MethodGet, nil, common.SUCCESS)
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data["setting"], &fields); err != nil {
			t.Fatal(err)
		}
		return fields
	}
	legacy := get()
	delete(legacy, "transparentRouteOnly")
	delete(legacy, "preserveResolvConf")
	body, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	send("PATCH", []byte(`{"transparentRouteOnly":"override","preserveResolvConf":true}`), common.SUCCESS)
	send("PUT", body, common.SUCCESS)
	send("PATCH", []byte(`{"novice":true}`), common.SUCCESS)
	for _, method := range []string{"PATCH", "PUT"} {
		for _, bad := range []string{`{"transparentRouteOnly":"other","preserveResolvConf":false}`, `{"preserveResolvConf":null}`, `{"preserveResolvConf":0}`, `{"transparentRouteOnly":null}`, `{"transparentRouteOnly":true}`, `{"transparentRouteOnly":""}`, `null`, `[]`} {
			send(method, []byte(bad), common.FAIL)
		}
	}
	got := get()
	if string(got["transparentRouteOnly"]) != `"override"` || string(got["preserveResolvConf"]) != "true" || string(got["novice"]) != "true" {
		t.Fatal("older client or malformed request reset existing preferences")
	}
	failed := send(http.MethodPost, nil, common.FAIL)
	if string(failed["preserveResolvConf"]) != "true" || string(failed["coreState"]) != `"stopped"` || string(failed["running"]) != "false" {
		t.Fatal("resolver failure did not report saved settings and core state")
	}
	send("PATCH", []byte(`{"preserveResolvConf":false,"transparentRouteOnly":"inherit"}`), common.SUCCESS)
	if got := get(); string(got["transparentRouteOnly"]) != `"inherit"` || string(got["preserveResolvConf"]) != "false" {
		t.Fatal("explicit reset failed")
	}
}
