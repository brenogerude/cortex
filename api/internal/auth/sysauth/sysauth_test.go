// internal/auth/sysauth/sysauth_test.go
package sysauth

import (
	"context"
	"errors"
	"os/user"
	"strings"
	"testing"
)

type call struct {
	stdin []byte
	argv  []string
}

func TestSystemVerify(t *testing.T) {
	const good = "s3cret"
	testCases := []struct {
		given, when, then string
		name, pass        string
		uid, gid          string
		groups            []string
		euid              int
		chkpwdExit        int
		expiryExit        int
		startErr          error
		wantErr           bool
		wantCalls         int
		check             func(t *testing.T, calls []call)
	}{
		{given: "a cortex member", when: "the password is correct", then: "login succeeds",
			name: "alice", pass: good, uid: "1000", gid: "1000", groups: []string{"1000", "990"}, wantCalls: 2},
		{given: "a cortex member", when: "the helper rejects the password (exit 7)", then: "denied",
			name: "alice", pass: "wrong", uid: "1000", gid: "1000", groups: []string{"990"}, chkpwdExit: 7, wantErr: true, wantCalls: 1},
		{given: "root", when: "the password is correct", then: "denied",
			name: "root", pass: good, uid: "0", gid: "0", groups: []string{"0", "990"}, wantErr: true, wantCalls: 1},
		{given: "a user outside the group", when: "the password is correct", then: "denied",
			name: "bob", pass: good, uid: "1001", gid: "1001", groups: []string{"1001", "27"}, wantErr: true, wantCalls: 1},
		{given: "an expired member", when: "chkexpiry exits 1", then: "denied",
			name: "alice", pass: good, uid: "1000", gid: "1000", groups: []string{"990"}, expiryExit: 1, wantErr: true, wantCalls: 2},
		{given: "a path-like username", when: "name is ../x", then: "denied without running the helper",
			name: "../x", pass: good, wantErr: true, wantCalls: 0},
		{given: "a member", when: "the password is 513 bytes", then: "denied without running the helper",
			name: "alice", pass: strings.Repeat("a", 513), wantErr: true, wantCalls: 0},
		{given: "no helper binary", when: "exec fails to start", then: "denied",
			name: "alice", pass: good, uid: "1000", gid: "1000", groups: []string{"990"}, startErr: errors.New("exec: not found"), wantErr: true, wantCalls: 1},
		{given: "a member", when: "the password is checked", then: "stdin carries pass followed by NUL",
			name: "alice", pass: good, uid: "1000", gid: "990", groups: nil, wantCalls: 2,
			check: func(t *testing.T, calls []call) {
				if string(calls[0].stdin) != good+"\x00" {
					t.Fatalf("stdin = %q", calls[0].stdin)
				}
				if got := strings.Join(calls[0].argv, " "); got != "/usr/sbin/unix_chkpwd alice nonull" {
					t.Fatalf("argv = %q", got)
				}
				if got := strings.Join(calls[1].argv, " "); got != "/usr/sbin/unix_chkpwd alice chkexpiry" {
					t.Fatalf("argv = %q", got)
				}
			}},
		{given: "a non-root process", when: "the helper runs", then: "argv starts with sudo -n",
			name: "alice", pass: good, uid: "1000", gid: "1000", groups: []string{"990"}, euid: 1000, wantCalls: 2,
			check: func(t *testing.T, calls []call) {
				for _, c := range calls {
					if len(c.argv) < 3 || c.argv[0] != "sudo" || c.argv[1] != "-n" || c.argv[2] != "/usr/sbin/unix_chkpwd" {
						t.Fatalf("argv = %q", c.argv)
					}
				}
			}},
	}

	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			var calls []call
			s := System{
				Run: func(_ context.Context, stdin []byte, argv ...string) (int, error) {
					calls = append(calls, call{stdin: stdin, argv: argv})
					if tc.startErr != nil {
						return -1, tc.startErr
					}
					if argv[len(argv)-1] == "chkexpiry" {
						return tc.expiryExit, nil
					}
					return tc.chkpwdExit, nil
				},
				Lookup: func(name string) (*user.User, error) {
					return &user.User{Username: name, Uid: tc.uid, Gid: tc.gid}, nil
				},
				LookupGroup: func(name string) (*user.Group, error) {
					if name != "cortex" {
						t.Fatalf("group = %q", name)
					}
					return &user.Group{Name: name, Gid: "990"}, nil
				},
				Groups: func(*user.User) ([]string, error) { return tc.groups, nil },
				Euid:   func() int { return tc.euid },
			}
			err := s.Verify(context.Background(), tc.name, tc.pass)
			if tc.wantErr {
				if !errors.Is(err, ErrDenied) {
					t.Fatalf("err = %v, want ErrDenied", err)
				}
			} else if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			if len(calls) != tc.wantCalls {
				t.Fatalf("helper calls = %d, want %d", len(calls), tc.wantCalls)
			}
			if tc.check != nil {
				tc.check(t, calls)
			}
		})
	}
}
