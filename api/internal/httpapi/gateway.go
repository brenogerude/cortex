// internal/httpapi/gateway.go - routes for the Network page (interfaces and
// their own settings, DHCP renew/release, the .local name, LAN gateway, VPN
// and its policy rules). Every answer carries the fresh page so
// the UI shows the real state even after a refused change. The local address
// the request arrived on is passed down: the gateway refuses to touch the
// interface that carries it.
package httpapi

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/gateway"
	"cortex/api/internal/types"
)

// GatewayService is implemented by gateway.Service.
type GatewayService interface {
	Get(ctx context.Context, mgmt string) (types.GatewayData, error)
	SetLan(ctx context.Context, lan *types.LanConfig, mgmt string) (types.GatewayData, error)
	DnsServers(ctx context.Context) types.DnsServers
	SetVpn(ctx context.Context, r types.VpnRequest, mgmt string) (types.GatewayData, error)
	SetPolicies(ctx context.Context, r types.PoliciesRequest, mgmt string) (types.GatewayData, error)
	SetReservations(ctx context.Context, rs []types.DhcpReservation, mgmt string) (types.GatewayData, error)
	RenameClient(ctx context.Context, mac, name, mgmt string) (types.GatewayData, error)
	ForgetClient(ctx context.Context, ip, mgmt string) (types.GatewayData, error)
	CleanClients(ctx context.Context, mgmt string) (types.GatewayData, error)
	Confirm(ctx context.Context, mgmt string) (types.GatewayData, error)
	SwitchUsb(ctx context.Context, device, mgmt string) (types.GatewayData, error)
	SetIface(ctx context.Context, iface string, c *types.IfaceConfig, mgmt string) (types.GatewayData, error)
	DhcpAction(ctx context.Context, iface, action, mgmt string) (types.GatewayData, error)
	SetMdns(ctx context.Context, r types.MdnsRequest, mgmt string) (types.GatewayData, error)
	DnsmasqAction(ctx context.Context, action, mgmt string) (types.GatewayData, error)
	RepairRouting(ctx context.Context, mgmt string) (types.GatewayData, error)
	SetAutoHeal(ctx context.Context, enabled bool, mgmt string) (types.GatewayData, error)
	// HostOnly: no router routes (LAN, VPN, policies, dnsmasq, routing
	// repair, auto-heal); the node manages only its own host network.
	HostOnly() bool
	Firewall(ctx context.Context) (types.FirewallData, error)
	SetFirewall(ctx context.Context, f types.FirewallConfig, mgmt string) (types.FirewallData, error)
}

// WithGateway mounts the Network page routes.
func WithGateway(g GatewayService) Option {
	return func(h *handlers) { h.gateway = g }
}

// localIP is the server-side address of the connection.
func localIP(c *gin.Context) string {
	a, ok := c.Request.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return ""
	}
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return ""
	}
	return host
}

func registerGateway(api *gin.RouterGroup, h *handlers) {
	g := h.gateway
	if g == nil {
		return
	}
	bind := func(c *gin.Context, v any) bool {
		if err := c.ShouldBindJSON(v); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return false
		}
		return true
	}
	api.GET("/gateway", func(c *gin.Context) {
		v, err := g.Get(c.Request.Context(), localIP(c))
		respondGateway(c, v, err)
	})
	registerHostNet(api, g, bind)
	if g.HostOnly() {
		return
	}
	api.GET("/gateway/firewall", func(c *gin.Context) {
		v, err := g.Firewall(c.Request.Context())
		respondFirewall(c, v, err)
	})
	api.PUT("/gateway/firewall", func(c *gin.Context) {
		var f types.FirewallConfig
		if bind(c, &f) {
			v, err := g.SetFirewall(c.Request.Context(), f, localIP(c))
			respondFirewall(c, v, err)
		}
	})
	api.GET("/gateway/dns", func(c *gin.Context) {
		c.JSON(http.StatusOK, g.DnsServers(c.Request.Context()))
	})
	api.PUT("/gateway/lan", func(c *gin.Context) {
		var r types.LanRequest
		if bind(c, &r) {
			v, err := g.SetLan(c.Request.Context(), r.Lan, localIP(c))
			respondGateway(c, v, err)
		}
	})
	api.PUT("/gateway/vpn", func(c *gin.Context) {
		var r types.VpnRequest
		if bind(c, &r) {
			v, err := g.SetVpn(c.Request.Context(), r, localIP(c))
			respondGateway(c, v, err)
		}
	})
	api.PUT("/gateway/policies", func(c *gin.Context) {
		var r types.PoliciesRequest
		if bind(c, &r) {
			v, err := g.SetPolicies(c.Request.Context(), r, localIP(c))
			respondGateway(c, v, err)
		}
	})
	api.PUT("/gateway/reservations", func(c *gin.Context) {
		var r types.ReservationsRequest
		if bind(c, &r) {
			v, err := g.SetReservations(c.Request.Context(), r.Reservations, localIP(c))
			respondGateway(c, v, err)
		}
	})
	api.PUT("/gateway/clients/name", func(c *gin.Context) {
		var r types.RenameClientRequest
		if bind(c, &r) {
			v, err := g.RenameClient(c.Request.Context(), r.MAC, r.Name, localIP(c))
			respondGateway(c, v, err)
		}
	})
	api.POST("/gateway/clients/forget", func(c *gin.Context) {
		var r types.ForgetClientRequest
		if bind(c, &r) {
			v, err := g.ForgetClient(c.Request.Context(), r.IP, localIP(c))
			respondGateway(c, v, err)
		}
	})
	api.POST("/gateway/clients/clean", func(c *gin.Context) {
		v, err := g.CleanClients(c.Request.Context(), localIP(c))
		respondGateway(c, v, err)
	})
	api.POST("/gateway/dnsmasq", func(c *gin.Context) {
		var r types.DnsmasqActionRequest
		if bind(c, &r) {
			v, err := g.DnsmasqAction(c.Request.Context(), r.Action, localIP(c))
			respondGateway(c, v, err)
		}
	})
	api.POST("/gateway/routing/repair", func(c *gin.Context) {
		v, err := g.RepairRouting(c.Request.Context(), localIP(c))
		respondGateway(c, v, err)
	})
	api.PUT("/gateway/autoheal", func(c *gin.Context) {
		var r types.AutoHealRequest
		if bind(c, &r) {
			v, err := g.SetAutoHeal(c.Request.Context(), r.Enabled, localIP(c))
			respondGateway(c, v, err)
		}
	})
}

// registerHostNet mounts the host network routes every node serves for
// itself (capability baseline "net"): the page, its ports, their DHCP
// leases, the .local name, the USB NIC mode and the confirmation of a
// pending change.
func registerHostNet(api *gin.RouterGroup, g GatewayService, bind func(*gin.Context, any) bool) {
	api.POST("/gateway/confirm", func(c *gin.Context) {
		v, err := g.Confirm(c.Request.Context(), localIP(c))
		respondGateway(c, v, err)
	})
	api.POST("/gateway/usb-switch", func(c *gin.Context) {
		var r types.UsbSwitchRequest
		if bind(c, &r) {
			v, err := g.SwitchUsb(c.Request.Context(), r.Device, localIP(c))
			respondGateway(c, v, err)
		}
	})
	api.PUT("/gateway/iface", func(c *gin.Context) {
		var r types.IfaceRequest
		if bind(c, &r) {
			v, err := g.SetIface(c.Request.Context(), r.Iface, r.Config, localIP(c))
			respondGateway(c, v, err)
		}
	})
	api.POST("/gateway/dhcp", func(c *gin.Context) {
		var r types.DhcpActionRequest
		if bind(c, &r) {
			v, err := g.DhcpAction(c.Request.Context(), r.Iface, r.Action, localIP(c))
			respondGateway(c, v, err)
		}
	})
	api.PUT("/gateway/mdns", func(c *gin.Context) {
		var r types.MdnsRequest
		if bind(c, &r) {
			v, err := g.SetMdns(c.Request.Context(), r, localIP(c))
			respondGateway(c, v, err)
		}
	})
}

// respondFirewall answers like respondGateway, with the firewall page.
func respondFirewall(c *gin.Context, v types.FirewallData, err error) {
	if err == nil {
		c.JSON(http.StatusOK, gin.H{"firewall": v})
		return
	}
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, gateway.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, gateway.ErrPending), errors.Is(err, gateway.ErrBusy):
		code = http.StatusConflict
	default:
		log.Printf("gateway firewall: %v", err)
	}
	body := gin.H{"error": err.Error()}
	if v.Rules != nil {
		body["firewall"] = v
	}
	c.JSON(code, body)
}

func respondGateway(c *gin.Context, v types.GatewayData, err error) {
	if err == nil {
		c.JSON(http.StatusOK, gin.H{"gateway": v})
		return
	}
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, gateway.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, gateway.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, gateway.ErrPending), errors.Is(err, gateway.ErrBusy):
		code = http.StatusConflict
	default:
		log.Printf("gateway: %v", err)
	}
	body := gin.H{"error": err.Error()}
	if v.Links != nil {
		body["gateway"] = v
	}
	c.JSON(code, body)
}
