// lib/docker/access.go - the service user's way to the engine's socket.
// Docker gives it to one group (docker). A process keeps the groups it
// started with, so a user just added to it must be restarted.
package docker

import (
	"context"
	"fmt"
	"os"
	"os/user"
	"slices"
	"strconv"
	"syscall"
)

// Access is what Grant needs from the host.
type Access struct {
	// Owner is the socket's group id.
	Owner func() (int, error)
	// Groups are the group ids this process runs with.
	Groups func() ([]int, error)
	// Member reports whether the user database puts this user in group gid,
	// and names both.
	Member func(gid int) (userName, group string, member bool, err error)
	Run    func(ctx context.Context, argv []string) (string, error)
}

// HostAccess reads the real host for the socket at path.
func HostAccess(path string, run func(ctx context.Context, argv []string) (string, error)) Access {
	return Access{
		Owner: func() (int, error) {
			fi, err := os.Stat(path)
			if err != nil {
				return 0, err
			}
			st, ok := fi.Sys().(*syscall.Stat_t)
			if !ok {
				return 0, fmt.Errorf("%s: owner unknown", path)
			}
			return int(st.Gid), nil
		},
		Groups: os.Getgroups,
		Member: func(gid int) (string, string, bool, error) {
			u, err := user.Current()
			if err != nil {
				return "", "", false, err
			}
			g, err := user.LookupGroupId(strconv.Itoa(gid))
			if err != nil {
				return "", "", false, err
			}
			ids, err := u.GroupIds()
			return u.Username, g.Name, slices.Contains(ids, g.Gid), err
		},
		Run: run,
	}
}

// Grant makes sure this user is in the socket's group. restart: it is now,
// but this process started without it. An error says why access cannot be
// given that way.
func (a Access) Grant(ctx context.Context) (restart bool, err error) {
	gid, err := a.Owner()
	if err != nil {
		return false, err
	}
	if gid == 0 {
		return false, fmt.Errorf("the socket belongs to root's group")
	}
	have, err := a.Groups()
	if err != nil {
		return false, err
	}
	name, group, member, err := a.Member(gid)
	if err != nil {
		return false, err
	}
	if slices.Contains(have, gid) {
		return false, fmt.Errorf("%s is in group %s, but the socket still refuses it", name, group)
	}
	if !member {
		if out, err := a.Run(ctx, []string{"usermod", "-aG", group, name}); err != nil {
			return false, fmt.Errorf("add %s to group %s: %v: %s", name, group, err, out)
		}
	}
	return true, nil
}
