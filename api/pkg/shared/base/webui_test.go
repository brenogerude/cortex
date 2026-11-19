package base

import "testing"

func TestWebUIAddr(t *testing.T) {
	cases := []struct {
		given, when, then string
		b                 Binary
		want              string
	}{
		{given: "cortex-core", when: "it runs as a node", then: "its web UI opens on the master's port", b: Core, want: "0.0.0.0:8080"},
		{given: "the storage daemon", when: "it runs", then: "no web UI of its own", b: Storaged, want: ""},
		{given: "the network daemon", when: "it runs", then: "no web UI of its own", b: Networkd, want: ""},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			if got := c.b.webUIAddr(); got != c.want {
				t.Fatalf("webUIAddr = %q, want %q", got, c.want)
			}
		})
	}
}
