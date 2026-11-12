// lib/sudo - cleans sudo's own chatter out of a command's combined output.
//
// sudo prints warnings such as "sudo: unable to resolve host nas: Name or
// service not known" on stderr before running the command (here: the
// hostname is missing from /etc/hosts and systemd-resolved is off). With
// CombinedOutput that line lands in front of the command's answer, and an
// exact check like `systemctl is-active X` == "active" then reads every
// running unit as stopped. The command's own output never starts with
// "sudo: ", so those lines are dropped.
package sudo

import "strings"

// Noise reports whether a line is sudo's own warning, not the command's.
func Noise(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "sudo: ") }

// Clean returns out without sudo's lines, trimmed. When nothing else is left
// (sudo itself failed, e.g. "sudo: a password is required") the original
// text is kept so the error stays readable.
func Clean(out []byte) string {
	text := strings.TrimSpace(string(out))
	if !strings.Contains(text, "sudo: ") {
		return text
	}
	var keep []string
	for _, l := range strings.Split(text, "\n") {
		if !Noise(l) {
			keep = append(keep, l)
		}
	}
	cleaned := strings.TrimSpace(strings.Join(keep, "\n"))
	if cleaned == "" {
		return text
	}
	return cleaned
}
