package controller

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/v2rayA/v2rayA/db"
)

func TestTrafficHistoryAPI(t *testing.T) {
	database, err := db.OpenStandalone(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := db.InitSchema(database); err != nil {
		t.Fatal(err)
	}
	if err := db.TrafficHistory.Start(database); err != nil {
		t.Fatal(err)
	}
	defer db.TrafficHistory.Stop()
	router := gin.New()
	router.GET("/trafficHistory", GetTrafficHistory)
	router.PUT("/trafficHistory/settings", PutTrafficHistorySettings)
	request := func(method, path, body, wantCode string) db.TrafficWindow {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, r)
		var resp struct {
			Code string
			Data db.TrafficWindow
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Code != wantCode {
			t.Fatalf("unexpected response: %s, %v", w.Body, err)
		}
		return resp.Data
	}
	if w := request("GET", "/trafficHistory", "", "SUCCESS"); w.Enabled || len(w.Buckets) != 24 || w.BucketSeconds != 3600 || w.Buckets[23].HourStart-w.Buckets[0].HourStart != 23*3600 {
		t.Fatalf("new window: %+v", w)
	}
	request("GET", "/trafficHistory?range=week", "", "FAIL")
	request("PUT", "/trafficHistory/settings", "{}", "FAIL")
	request("PUT", "/trafficHistory/settings", `{"enabled":null}`, "FAIL")
	request("PUT", "/trafficHistory/settings", `{"enabled":"invalid"}`, "FAIL")
	request("PUT", "/trafficHistory/settings", `{"enabled":true}`, "SUCCESS")
	if w := request("GET", "/trafficHistory?range=7d", "", "SUCCESS"); !w.Enabled || len(w.Buckets) != 168 {
		t.Fatalf("enabled week: %+v", w)
	}
	request("PUT", "/trafficHistory/settings", `{"enabled":false}`, "SUCCESS")
	if w := request("GET", "/trafficHistory?range=24h", "", "SUCCESS"); w.Enabled {
		t.Fatal("still enabled")
	}
}
