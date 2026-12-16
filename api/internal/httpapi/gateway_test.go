package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"cortex/api/internal/auth"
	"cortex/api/internal/gateway"
	"cortex/api/internal/persist"
	"cortex/api/internal/store"
)

// newGatewayServer wires the real gateway over its fake host; the adapter is
// already a network card.
func newGatewayServer(t *testing.T) *httptest.Server {
	t.Helper()
	dir := t.TempDir()
	ps, err := persist.New(filepath.Join(dir, "data"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	host := gateway.NewFakeHost(filepath.Join(dir, "net"), filepath.Join(dir, "usb"), filepath.Join(dir, "sys"), true)
	g := gateway.New(gateway.Deps{Run: host.Run, LookupDNS: host.LookupDNS, NetDir: filepath.Join(dir, "net"), SysUSB: filepath.Join(dir, "usb"),
		StateFile: filepath.Join(dir, "gateway.json"), SysctlConf: filepath.Join(dir, "90-cortex-forward.conf"),
		ForwardProc: filepath.Join(dir, "ip_forward"), DnsmasqConf: filepath.Join(dir, "dnsmasq.conf"),
		DnsmasqUnit: filepath.Join(dir, "dnsmasq.service"), AvahiConf: filepath.Join(dir, "avahi.conf"), HostsFile: filepath.Join(dir, "hosts"),
		WriteFile: func(p string, b []byte, m os.FileMode) error { return os.WriteFile(p, b, m) }})
	srv := httptest.NewServer(New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), ps, fstest.MapFS{}, WithGateway(g)))
	t.Cleanup(srv.Close)
	return srv
}

func TestGatewayRoutes(t *testing.T) {
	lanBody := `{"lan":{"iface":"` + gateway.FakeUsbNIC + `","address":"10.42.0.1/24","dhcp":true,"dns":["192.168.1.100"]}}`
	cases := []struct {
		given, when, then string
		steps             [][3]string // method, path, body
		wantCode          int
		wantBody          string
	}{
		{"the fake NAS", "GET /gateway", "the page lists end1 as the WAN", [][3]string{{"GET", "/api/gateway", ""}}, 200, `"wanIface":"end1"`},
		{"the fake NAS", "the WAN is offered as the LAN", "400 with the reason", [][3]string{{"PUT", "/api/gateway/lan", `{"lan":{"iface":"end1","address":"10.42.0.1/24"}}`}}, 400, "default route"},
		{"the fake NAS", "the DNS servers are asked for", "AdGuard is one", [][3]string{{"GET", "/api/gateway/dns", ""}}, 200, `"name":"adguard","container":true,"address":"172.18.0.53","problem":""`},
		{"the fake NAS", "a body is not JSON", "400", [][3]string{{"PUT", "/api/gateway/lan", `nope`}}, 400, "invalid body"},
		{"the fake NAS", "the USB NIC becomes the LAN", "200 with a pending change", [][3]string{{"PUT", "/api/gateway/lan", lanBody}}, 200, `"pending":{"summary":"LAN 10.42.0.1/24 on`},
		{"a pending change", "a second change comes", "409", [][3]string{{"PUT", "/api/gateway/lan", lanBody}, {"PUT", "/api/gateway/lan", lanBody}}, 409, "waiting for confirmation"},
		{"a pending change", "it is confirmed", "200 and nothing pending", [][3]string{{"PUT", "/api/gateway/lan", lanBody}, {"POST", "/api/gateway/confirm", ""}}, 200, `"pending":null`},
		{"nothing pending", "revert is asked", "404", [][3]string{{"POST", "/api/gateway/revert", ""}}, 404, "nothing to revert"},
		{"no LAN", "a VPN rule is saved", "400", [][3]string{{"PUT", "/api/gateway/policies", `{"policies":[{"address":"10.42.0.5","enabled":true}]}`}}, 400, "LAN gateway first"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			srv := newGatewayServer(t)
			var code int
			var body string
			for _, s := range c.steps {
				req, _ := http.NewRequest(s[0], srv.URL+s[1], strings.NewReader(s[2]))
				req.Header.Set("Content-Type", "application/json")
				res, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				b, _ := io.ReadAll(res.Body)
				res.Body.Close()
				code, body = res.StatusCode, string(b)
			}
			if code != c.wantCode || !strings.Contains(body, c.wantBody) {
				t.Fatalf("got %d %s", code, body)
			}
		})
	}
}
