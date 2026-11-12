package sudo

import "testing"

func TestClean(t *testing.T) {
	const warn = "sudo: unable to resolve host nas: Name or service not known"
	cases := []struct {
		given, then, in, want string
	}{
		{"a clean answer", "it is returned trimmed", "active\n", "active"},
		{"the hostname warning before is-active", "only the answer is left", warn + "\nactive\n", "active"},
		{"the warning before JSON", "the JSON is untouched", warn + "\n[{\"ifname\":\"end1\"}]", "[{\"ifname\":\"end1\"}]"},
		{"sudo itself failing", "its message is kept", "sudo: a password is required", "sudo: a password is required"},
		{"a command line mentioning sudo mid-line", "it is kept", "ran: sudo: x\nok", "ran: sudo: x\nok"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN cleaned -> THEN "+c.then, func(t *testing.T) {
			if got := Clean([]byte(c.in)); got != c.want {
				t.Fatalf("got %q want %q", got, c.want)
			}
		})
	}
}
