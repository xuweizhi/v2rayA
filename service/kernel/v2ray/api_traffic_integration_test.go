package v2ray

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/db"
	"golang.org/x/net/proxy"
	"google.golang.org/grpc"
)

// Compare the persisted history with the real main core's StatsService. A
// concurrent standalone core (like a probe) and pre-baseline counters of a
// replacement main core must never enter the aggregate.
func TestTrafficHistoryWithRealCore(t *testing.T) {
	bin := os.Getenv("V2RAYA_TEST_CORE")
	if bin == "" {
		t.Skip("set V2RAYA_TEST_CORE for core integration")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	listen := func() net.Listener {
		t.Helper()
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		check(err)
		return l
	}
	database, err := db.OpenStandalone(filepath.Join(t.TempDir(), "stats.db"))
	check(err)
	defer database.Close()
	check(db.InitSchema(database))
	check(db.TrafficHistory.Start(database))
	defer db.TrafficHistory.Stop()
	check(db.TrafficHistory.SetEnabled(true))
	type statsCore struct {
		port   int
		api    *grpc.ClientConn
		dialer proxy.Dialer
	}
	startCore := func() statsCore {
		t.Helper()
		api, socks := listen(), listen()
		apiPort := api.Addr().(*net.TCPAddr).Port
		socksPort := socks.Addr().(*net.TCPAddr).Port
		config := fmt.Sprintf(`{
			"log":{"loglevel":"warning"},
			"stats":{},"policy":{"system":{"statsInboundUplink":true,"statsInboundDownlink":true}},
			"api":{"tag":"api-out","services":["StatsService"]},
			"inbounds":[
				{"tag":"api-in","listen":"127.0.0.1","port":%d,"protocol":"dokodemo-door","settings":{"address":"127.0.0.1"}},
				{"tag":"socks","listen":"127.0.0.1","port":%d,"protocol":"socks","settings":{"auth":"noauth"}}],
			"outbounds":[{"tag":"direct","protocol":"freedom","settings":{"finalRules":[{"action":"allow","ip":["127.0.0.1/32"]}]}}],
			"routing":{"rules":[{"type":"field","inboundTag":["api-in"],"outboundTag":"api-out"}]}
		}`, apiPort, socksPort)
		file := filepath.Join(t.TempDir(), "config.json")
		check(os.WriteFile(file, []byte(config), 0600))
		cmd := exec.Command(bin, "run", "-c", file)
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		check(api.Close())
		check(socks.Close())
		check(cmd.Start())
		t.Cleanup(func() {
			cmd.Process.Kill()
			cmd.Wait()
			if t.Failed() {
				t.Log(output.String())
			}
		})
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		apiConn, err := grpc.DialContext(ctx, api.Addr().String(), grpc.WithInsecure(), grpc.WithBlock())
		check(err)
		t.Cleanup(func() { apiConn.Close() })
		dialer, err := proxy.SOCKS5("tcp", socks.Addr().String(), nil, &net.Dialer{Timeout: 3 * time.Second})
		check(err)
		return statsCore{apiPort, apiConn, dialer}
	}
	echo := listen()
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(3 * time.Second))
				var n uint32
				if binary.Read(c, binary.BigEndian, &n) == nil {
					io.CopyN(c, c, int64(n))
				}
			}()
		}
	}()
	transfer := func(core statsCore, size int) {
		t.Helper()
		conn, err := core.dialer.Dial("tcp", echo.Addr().String())
		check(err)
		defer conn.Close()
		check(conn.SetDeadline(time.Now().Add(3 * time.Second)))
		check(binary.Write(conn, binary.BigEndian, uint32(size)))
		payload := bytes.Repeat([]byte("x"), size)
		_, err = io.Copy(conn, bytes.NewReader(payload))
		check(err)
		_, err = io.ReadFull(conn, payload)
		check(err)
	}
	totals := func(core statsCore) TrafficTotals {
		t.Helper()
		totals, err := getTrafficTotals(context.Background(), core.api)
		check(err)
		return totals
	}
	afterTransfer := func(core statsCore, before TrafficTotals, size int) TrafficTotals {
		t.Helper()
		transfer(core, size)
		for limit := time.Now().Add(3 * time.Second); time.Now().Before(limit); {
			after := totals(core)
			if after.Uplink >= before.Uplink+int64(size) && after.Downlink >= before.Downlink+int64(size) {
				return after
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("incomplete counters for %d-byte transfer: %+v -> %+v", size, before, totals(core))
		return TrafficTotals{}
	}
	history := func() db.TrafficWindow {
		t.Helper()
		w, err := db.TrafficHistory.Window(time.Now(), 24)
		check(err)
		return w
	}
	await := func(predicate func(db.TrafficWindow) bool) db.TrafficWindow {
		t.Helper()
		for limit := time.Now().Add(6 * time.Second); time.Now().Before(limit); {
			w := history()
			if predicate(w) {
				return w
			}
			time.Sleep(40 * time.Millisecond)
		}
		w := history()
		t.Fatalf("timed out waiting for samples: %+v", w)
		return w
	}
	coverage := func(w db.TrafficWindow) int64 {
		var ms int64
		for _, b := range w.Buckets {
			ms += b.ObservedMs
		}
		return ms
	}
	first := startCore()
	second := startCore()
	stopFirst := TrafficProducer(first.port)
	defer stopFirst()
	await(func(w db.TrafficWindow) bool { return coverage(w) > 0 })
	before := totals(first)
	afterTransfer(second, totals(second), 192*1024)
	after := afterTransfer(first, before, 32*1024)
	if after.Uplink <= before.Uplink || after.Downlink <= before.Downlink {
		t.Fatalf("no core counters for transfer: %+v -> %+v", before, after)
	}
	wantUp, wantDown := after.Uplink-before.Uplink, after.Downlink-before.Downlink
	w := await(func(w db.TrafficWindow) bool { return w.UploadBytes == wantUp && w.DownloadBytes == wantDown })
	stopFirst()
	oldCoverage := coverage(w)
	stopSecond := TrafficProducer(second.port)
	defer stopSecond()
	await(func(w db.TrafficWindow) bool {
		return coverage(w) > oldCoverage && w.UploadBytes == wantUp && w.DownloadBytes == wantDown
	})
	before = totals(second)
	after = afterTransfer(second, before, 16*1024)
	wantUp += after.Uplink - before.Uplink
	wantDown += after.Downlink - before.Downlink
	await(func(w db.TrafficWindow) bool { return w.UploadBytes == wantUp && w.DownloadBytes == wantDown })
	stopSecond()
	check(db.TrafficHistory.Stop())
	check(db.TrafficHistory.Start(database))
	w = history()
	if w.UploadBytes != wantUp || w.DownloadBytes != wantDown {
		t.Fatalf("persisted %d/%d, want %d/%d", w.UploadBytes, w.DownloadBytes, wantUp, wantDown)
	}
	t.Logf("main-core observed and persisted %d up / %d down bytes across two core generations", wantUp, wantDown)
}
