package host

import (
	"fmt"
	"testing"
)

func TestParseListening(t *testing.T) {
	const tcp = `  sl  local_address rem_address   st tx_queue
   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000
   1: 0100007F:1F91 0100007F:C350 01 00000000:00000000
   2: junk 00000000:0000 0A
`
	const tcp6 = `   0: 00000000000000000000000000000000:0050 00000000000000000000000000000000:0000 0A 0
`
	for _, c := range []struct{ given, when, text, then string }{
		{"a listening and a connected socket", "tcp is read", tcp, "[{tcp 127.0.0.1 8080}]"},
		{"a socket on every address", "tcp6 is read", tcp6, "[{tcp :: 80}]"},
	} {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			if got := fmt.Sprint(parseListening(c.text, "tcp", "0A")); got != c.then {
				t.Fatalf("got %s", got)
			}
		})
	}
}
