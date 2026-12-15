package node

import (
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	cases := []struct {
		given, when, then string
		role, caps        string
		want              Spec
		wantErr           string
	}{
		{"no flags", "parsed", "a master with every capability", "", "", Spec{Master, []Capability{Containers, Network, Storage}}, ""},
		{"a master", "given storage only", "storage local", "master", "storage", Spec{Master, []Capability{Storage}}, ""},
		{"an agent", "given network|storage", "both, sorted", "agent", "storage|network", Spec{Agent, []Capability{Network, Storage}}, ""},
		{"an agent", "given a repeated capability", "it once", "Agent", "network,network", Spec{Agent, []Capability{Network}}, ""},
		{"an agent", "given no capability", "an error", "agent", "", Spec{}, "needs --capabilities"},
		{"a role", "unknown", "an error", "worker", "", Spec{}, "unknown role"},
		{"a capability", "unknown", "an error", "master", "gpu", Spec{}, "unknown capability"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			got, err := Parse(c.role, c.caps)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want %q", err, c.wantErr)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %+v %v, want %+v", got, err, c.want)
			}
			for _, cp := range c.want.Capabilities {
				if !got.Has(cp) {
					t.Fatalf("Has(%s) = false", cp)
				}
			}
		})
	}
}
