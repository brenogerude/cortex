// internal/backup/exec.go - the command runner contract and its error helpers.
package backup

import (
	"context"
	"errors"
	"strings"
)

// StreamFunc runs argv under key (or attaches to the command already running
// under it, see lib/detach), hands over each output line, and reports the
// process group once known. Cancelling ctx stops the command.
type StreamFunc func(ctx context.Context, key string, argv []string, line func(string), started func(pgid int)) error

// exitCode is the command's exit status, or -1 when it did not exit on its
// own (it could not start, or was killed).
func exitCode(err error) int {
	var ec interface{ ExitCode() int }
	if !errors.As(err, &ec) {
		return -1
	}
	return ec.ExitCode()
}

// firstWords trims a log line for an error message.
func firstWords(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
