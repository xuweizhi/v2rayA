// Generate minimal local geodata for the service integration tests.
// Run from core with "go run ./testdata/geoassets.go DIR".
package main

import (
	"log"
	"os"
	"path/filepath"

	"github.com/xtls/xray-core/common/geodata"
	"google.golang.org/protobuf/proto"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("expected an output directory")
	}
	dir := os.Args[1]
	if err := os.MkdirAll(dir, 0755); err != nil {
		log.Fatal(err)
	}
	save := func(name string, m proto.Message) {
		data, err := proto.Marshal(m)
		if err != nil {
			log.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, name), data, 0644); err != nil {
			log.Fatal(err)
		}
	}
	sites := &geodata.GeoSiteList{}
	for _, tag := range []string{"CN", "GOOGLE", "GEOLOCATION-!CN", "PRIVATE", "GFW"} {
		sites.Entry = append(sites.Entry, &geodata.GeoSite{Code: tag, Domain: []*geodata.Domain{{Type: geodata.Domain_Full, Value: "fixture.invalid"}}})
	}
	save("geosite.dat", sites)
	save("LoyalsoldierSite.dat", sites)
	ips := &geodata.GeoIPList{}
	for i, tag := range []string{"CN", "HK", "MO", "PRIVATE"} {
		ips.Entry = append(ips.Entry, &geodata.GeoIP{Code: tag, Cidr: []*geodata.CIDR{{Ip: []byte{192, 0, 2, byte(i + 1)}, Prefix: 32}}})
	}
	save("geoip.dat", ips)
}
