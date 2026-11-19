package base

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/capability"
	"cortex/api/internal/store"
	"cortex/api/internal/types"
	"cortex/api/pkg/shared/node"
	"cortex/api/pkg/shared/rpc"
)

func TestModuleProxyOwns(t *testing.T) {
	cases := []struct {
		given, when, then string
		mods              []string
		path              string
		want              bool
	}{
		{"storage installed beside the core", "a pool path", "the module owns it", []string{"storage"}, "/api/pools/x", true},
		{"storage installed beside the core", "a gateway path", "no module owns it", []string{"storage"}, "/api/gateway/lan", false},
		{"no module installed", "a pool path", "nothing owns it", nil, "/api/pools/x", false},
		{"storage installed beside the core", "a core path (disks)", "the core serves it itself", []string{"storage"}, "/api/disks", false},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			p := newModuleProxy("opi5", capability.New(node.Spec{Role: node.Agent}, "opi5"), c.mods, nil)
			if got := p.Owns(c.path); got != c.want {
				t.Fatalf("Owns(%s) = %v", c.path, got)
			}
		})
	}
}

func TestModuleProxyForwardUnreachable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	p := newModuleProxy("opi5", capability.New(node.Spec{Role: node.Agent}, "opi5"), []string{"storage"},
		func(part string) (*rpc.Client, error) { return nil, errors.New("connection refused") })
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("GET", "/api/pools", nil)
	p.Forward(c)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "opi5-storage does not answer") {
		t.Fatalf("code %d body %s", rec.Code, rec.Body)
	}
}

func TestModuleProxyRefresh(t *testing.T) {
	cases := []struct {
		given, when, then string
		down              bool
		want              []types.CapabilityBinding
	}{
		{"storage installed beside the core", "it answers", "GET /api/node lists storage, available",
			false, []types.CapabilityBinding{{Name: "storage", Location: "remote", Node: "opi5-storage", Nodes: []string{"opi5-storage"}, Available: true}}},
		{"storage installed beside the core", "it does not answer", "storage is listed, unavailable",
			true, []types.CapabilityBinding{{Name: "storage", Location: "remote", Node: "opi5-storage", Nodes: []string{"opi5-storage"}}}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			caps := capability.New(node.Spec{Role: node.Agent}, "opi5")
			p := newModuleProxy("opi5", caps, []string{"storage"}, nil)
			p.refresh(context.Background(), func(ctx context.Context, part string) (*rpc.StatusReply, error) {
				if c.down {
					return nil, errors.New("down")
				}
				return &rpc.StatusReply{}, nil
			})
			if got := caps.Info().Capabilities; !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestMirrorCards(t *testing.T) {
	cases := []struct {
		given, when, then string
		body              string
		ok                bool
		want              string // the scrub card's data, "" when absent
	}{
		{"the storage module beside the core answers", "its state has a scrub card", "the core's state carries it",
			`{"cards":{"scrub":{"data":{"pools":1},"lastRun":"t","lastOK":"t"}}}`, true, `{"pools":1}`},
		{"the storage module does not answer", "the core mirrors", "no card is invented", "", false, ""},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			st := store.New()
			ctx, cancel := context.WithCancel(context.Background())
			get := func(context.Context, string) ([]byte, bool, error) {
				cancel() // one round is enough
				return []byte(c.body), c.ok, nil
			}
			mirrorCards(ctx, get, st, storageCards, time.Hour)
			slot, found := st.Card(types.CardScrub)
			got := ""
			if found {
				b, _ := json.Marshal(slot.Data)
				got = string(b)
			}
			if got != c.want {
				t.Fatalf("scrub card %q, want %q", got, c.want)
			}
		})
	}
}

func TestLocalModuleOnline(t *testing.T) {
	cases := []struct {
		given, when, then string
		mods              []string
		down              bool
		want              bool
	}{
		{"a network module beside the core", "it answers", "the core's gateway loop yields", []string{"network"}, false, true},
		{"a network module beside the core", "it does not answer", "the core keeps the host network", []string{"network"}, true, false},
		{"only a storage module beside the core", "it answers", "nothing to yield to", []string{"storage"}, false, false},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			caps := capability.New(node.Spec{Role: node.Agent}, "opi5")
			p := newModuleProxy("opi5", caps, c.mods, nil)
			p.refresh(context.Background(), func(context.Context, string) (*rpc.StatusReply, error) {
				if c.down {
					return nil, errors.New("down")
				}
				return &rpc.StatusReply{}, nil
			})
			if got := localModuleOnline(caps, node.Network); got != c.want {
				t.Fatalf("got %v", got)
			}
		})
	}
}
