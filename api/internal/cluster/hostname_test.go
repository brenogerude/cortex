package cluster

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestRenameNode(t *testing.T) {
	cases := []struct {
		given, when, then string
		node, name        string
		noRename          bool
		renameErr         error
		wantErr           string
		wantRenamed       string
	}{
		{given: "the master's own host", when: "renamed to Think-Centre", then: "this host is renamed, lowercased",
			node: "local", name: " Think-Centre ", wantRenamed: "think-centre"},
		{given: "a name with a space", when: "renamed", then: "refused before anything runs",
			node: "local", name: "Think Center", wantErr: "not a valid hostname"},
		{given: "hostnamectl failing", when: "this host is renamed", then: "its error",
			node: "local", name: "nas", renameErr: errors.New("sudo: a password is required"), wantErr: "password is required"},
		{given: "a master that cannot rename", when: "this host is renamed", then: "refused",
			node: "local", name: "nas", noRename: true, wantErr: "cannot rename"},
		{given: "an instance that is not linked", when: "renamed", then: "not found",
			node: "ghost", name: "nas", wantErr: ErrNotFound.Error()},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			s, _, _ := newMaster(t, "")
			renamed := ""
			s.d.Rename = func(_ context.Context, name string) error {
				if c.renameErr != nil {
					return c.renameErr
				}
				renamed = name
				return nil
			}
			if c.noRename {
				s.d.Rename = nil
			}
			_, err := s.RenameNode(context.Background(), c.node, c.name)
			if (err == nil) != (c.wantErr == "") || (err != nil && !strings.Contains(err.Error(), c.wantErr)) {
				t.Fatalf("err = %v, want %q", err, c.wantErr)
			}
			if renamed != c.wantRenamed {
				t.Fatalf("renamed to %q, want %q", renamed, c.wantRenamed)
			}
		})
	}
}
