package pools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/lsblk"
)

// member returns a disk whose partition carries the given btrfs UUID.
func member(name, uuid string) lsblk.Node {
	n := blank(name)
	n.Children = []lsblk.Node{{Name: name + "1", Path: "/dev/" + name + "1", Type: "part", FSType: "btrfs", UUID: uuid}}
	return n
}

func TestHolding(t *testing.T) {
	cases := []struct {
		given, then string
		devs        []string
		want        []string
	}{
		{"a member of mounted tank", "tank holds it", []string{"/dev/sdx"}, []string{"tank"}},
		{"a blank disk", "no pool holds it", []string{"/dev/sda"}, []string{}},
		{"a member of an unmounted pool", "nothing has to be unmounted", []string{"/dev/sdo"}, []string{}},
		{"members of two mounted pools", "both are listed once", []string{"/dev/sdx", "/dev/sdy", "/dev/sdp"}, []string{"six", "tank"}},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN holding pools are listed -> THEN "+tc.then, func(t *testing.T) {
			w := newWorld()
			w.nodes["sdx"], w.nodes["sdy"] = member("sdx", "tank-uuid"), member("sdy", "tank-uuid")
			w.nodes["sdp"], w.nodes["sdo"] = member("sdp", "six-uuid"), member("sdo", "off-uuid")
			got, err := w.svc().Holding(context.Background(), tc.devs)
			if err != nil {
				t.Fatal(err)
			}
			names := []string{}
			for _, h := range got {
				names = append(names, h.Name)
			}
			if !reflect.DeepEqual(names, tc.want) {
				t.Fatalf("got %v, want %v", names, tc.want)
			}
		})
	}
}

func TestUnmountAndMount(t *testing.T) {
	cases := []struct {
		given, when, then string
		run               func(s *Service) error
		wantErr           error
		wantRan           []string
	}{
		{"mounted tank", "unmount is confirmed", "it is unmounted, nothing erased",
			func(s *Service) error { _, err := s.Unmount(context.Background(), "tank-uuid", "tank"); return err },
			nil, []string{"umount /mnt/tank"}},
		{"mounted tank", "the name is wrong", "nothing runs",
			func(s *Service) error { _, err := s.Unmount(context.Background(), "tank-uuid", "tnak"); return err },
			ErrInvalid, nil},
		{"an unmounted pool", "unmount is asked", "nothing runs",
			func(s *Service) error { _, err := s.Unmount(context.Background(), "off-uuid", "off"); return err },
			nil, nil},
		{"an unmounted pool with an fstab line", "mount is asked", "it is mounted where fstab says",
			func(s *Service) error { _, err := s.Mount(context.Background(), "off-uuid", false); return err },
			nil, []string{findOff, "mkdir -p /mnt/off", "mount -t btrfs UUID=off-uuid /mnt/off"}},
		{"a mounted pool", "mount is asked", "it is refused",
			func(s *Service) error { _, err := s.Mount(context.Background(), "tank-uuid", false); return err },
			ErrConflict, nil},
		{"an unmounted pool without fstab line", "mount is asked", "it is mounted at /mnt/<name> for this boot",
			func(s *Service) error { _, err := s.Mount(context.Background(), "old-uuid", false); return err },
			nil, []string{"find /mnt/old-data -mindepth 1 -printf %y %p\\n", "mkdir -p /mnt/old-data", "mount -t btrfs UUID=old-uuid /mnt/old-data"}},
		{"an unmounted pool whose mount point holds another disk", "mount is asked", "it is refused",
			func(s *Service) error { _, err := s.Mount(context.Background(), "busy-uuid", false); return err },
			ErrConflict, nil},
		{"an unmounted pool and a caller that already went away", "mount is asked", "the steps still run to the end",
			func(s *Service) error {
				ctx, cancel := context.WithCancel(context.Background())
				run := s.d.Run
				s.d.Run = func(c context.Context, argv []string) (string, error) {
					cancel() // the browser disconnects mid-run
					if c.Err() != nil {
						return "", c.Err()
					}
					return run(c, argv)
				}
				res, err := s.Mount(ctx, "off-uuid", false)
				if err == nil && res.Error != "" {
					err = errors.New(res.Error)
				}
				return err
			},
			nil, []string{findOff, "mkdir -p /mnt/off", "mount -t btrfs UUID=off-uuid /mnt/off"}},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := newWorld()
			w.pools = append(w.pools, types.Filesystem{UUID: "busy-uuid", Label: "busy", Devices: []string{"/dev/sdw"}})
			w.nodes["sdv"] = withPart("sdv", "ext4", "", "/mnt/busy")
			s := w.svc()
			s.d.Fstab = func(uuid string) string {
				if uuid == "off-uuid" {
					return "/mnt/off"
				}
				return ""
			}
			err := tc.run(s)
			if !errors.Is(err, tc.wantErr) && !(err == nil && tc.wantErr == nil) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if !reflect.DeepEqual(w.ran, tc.wantRan) {
				t.Fatalf("ran %v, want %v", w.ran, tc.wantRan)
			}
		})
	}
}

// findOff is the look into /mnt/off that every mount of off-uuid starts with.
const findOff = "find /mnt/off -mindepth 1 -printf %y %p\\n"

func TestMountGuardsTheMountPoint(t *testing.T) {
	const stash = "/var/lib/cortex/recovered/off-20261118-191500"
	cases := []struct {
		given, when, then string
		found             string
		failOn            string
		recover           bool
		locked            bool
		wantErr           error
		wantRan           []string
		wantWarn          string
	}{
		{"a missing mount point and the lock on", "mount is asked", "it is made, locked and mounted",
			"ERR:find: '/mnt/off': No such file or directory", "", false, true, nil,
			[]string{findOff, "mkdir -p /mnt/off", "chattr +i /mnt/off", "mount -t btrfs UUID=off-uuid /mnt/off"}, ""},
		{"an empty mount point and the lock off", "mount is asked", "it is mounted, the folder left as it is",
			"", "", false, false, nil,
			[]string{findOff, "mkdir -p /mnt/off", "mount -t btrfs UUID=off-uuid /mnt/off"}, ""},
		{"a mount point that cannot be read", "mount is asked", "nothing runs",
			"ERR:find: '/mnt/off': Permission denied", "", false, true, errAny, []string{findOff}, ""},
		{"empty folders apps made while the pool was missing", "mount is asked", "they are removed before the lock",
			"d /mnt/off/Downloads\nd /mnt/off/Media\nd /mnt/off/Media/Movies\n", "", false, true, nil,
			[]string{findOff, "mkdir -p /mnt/off", "find /mnt/off -mindepth 1 -depth -type d -empty -delete",
				"chattr +i /mnt/off", "mount -t btrfs UUID=off-uuid /mnt/off"}, ""},
		{"files written while the pool was missing", "mount is asked without recover", "it is refused and nothing moves",
			"d /mnt/off/Downloads\nf /mnt/off/Downloads/a.mkv\n", "", false, true, ErrConflict, []string{findOff}, ""},
		{"files written while the pool was missing", "mount is asked with recover", "they are moved aside, then copied into the pool",
			"d /mnt/off/Downloads\nf /mnt/off/Downloads/a.mkv\nl /mnt/off/link\n", "", true, true, nil,
			[]string{findOff, "mkdir -p /mnt/off", "mkdir -p " + stash,
				"find /mnt/off -mindepth 1 -maxdepth 1 -exec mv -t " + stash + " {} +",
				"chattr +i /mnt/off", "mount -t btrfs UUID=off-uuid /mnt/off",
				"mkdir -p /mnt/off/_recovered-20261118-191500", "cp -a " + stash + "/. /mnt/off/_recovered-20261118-191500/"},
			"2 stray file(s) copied into /mnt/off/_recovered-20261118-191500"},
		{"a filesystem without the immutable flag", "the lock fails", "the pool is still mounted, with a warning",
			"", "chattr", false, true, nil,
			[]string{findOff, "mkdir -p /mnt/off", "chattr +i /mnt/off", "mount -t btrfs UUID=off-uuid /mnt/off"},
			"lock the empty /mnt/off"},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := newWorld()
			w.found = map[string]string{"/mnt/off": strings.ReplaceAll(tc.found, "\\n", "\n")}
			w.failOn = tc.failOn
			s := w.svc()
			s.d.Fstab = func(uuid string) string {
				if uuid == "off-uuid" {
					return "/mnt/off"
				}
				return ""
			}
			s.d.Now = func() time.Time { return time.Date(2026, 11, 18, 19, 15, 0, 0, time.UTC) }
			s.d.LockFile = filepath.Join(t.TempDir(), "locks.json")
			if tc.locked {
				if err := os.WriteFile(s.d.LockFile, []byte(`{"off-uuid": true}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			res, err := s.Mount(context.Background(), "off-uuid", tc.recover)
			switch {
			case tc.wantErr == errAny && err == nil, tc.wantErr != errAny && !errors.Is(err, tc.wantErr) && !(err == nil && tc.wantErr == nil):
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if res.Error != "" {
				t.Fatalf("run failed: %s", res.Error)
			}
			if !reflect.DeepEqual(w.ran, tc.wantRan) {
				t.Fatalf("ran %q\nwant %q", w.ran, tc.wantRan)
			}
			if tc.wantWarn != "" && !strings.Contains(strings.Join(res.Warnings, " | "), tc.wantWarn) {
				t.Fatalf("warnings %q, want one containing %q", res.Warnings, tc.wantWarn)
			}
		})
	}
}

// errAny: the case expects some error, whatever its kind.
var errAny = errors.New("any error")

func TestFixBootMount(t *testing.T) {
	cases := []struct {
		given, when, then string
		uuid              string
		fixErr            error
		wantErr           error
		wantFixed         []string
		wantRan           []string
		wantRunError      bool
	}{
		{"a pool with an fstab line", "the boot mount is fixed", "its line is rewritten and systemd reloaded",
			"off-uuid", nil, nil, []string{"off-uuid"}, []string{"systemctl daemon-reload"}, false},
		{"a pool without an fstab line", "the boot mount is fixed", "it is refused",
			"old-uuid", nil, ErrInvalid, nil, nil, false},
		{"an unknown pool", "the boot mount is fixed", "it is not found",
			"nope", nil, ErrNotFound, nil, nil, false},
		{"an fstab that cannot be written", "the boot mount is fixed", "the run stops before the reload",
			"off-uuid", errors.New("read-only file system"), nil, []string{"off-uuid"}, nil, true},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := newWorld()
			s := w.svc()
			s.d.Fstab = func(uuid string) string {
				if uuid == "off-uuid" {
					return "/mnt/off"
				}
				return ""
			}
			var fixed []string
			s.d.FixFstab = func(uuid string) error { fixed = append(fixed, uuid); return tc.fixErr }
			res, err := s.FixBootMount(context.Background(), tc.uuid)
			if !errors.Is(err, tc.wantErr) && !(err == nil && tc.wantErr == nil) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if !reflect.DeepEqual(fixed, tc.wantFixed) || !reflect.DeepEqual(w.ran, tc.wantRan) {
				t.Fatalf("fixed %v ran %v, want %v %v", fixed, w.ran, tc.wantFixed, tc.wantRan)
			}
			if (res.Error != "") != tc.wantRunError {
				t.Fatalf("run error %q, want error %v", res.Error, tc.wantRunError)
			}
		})
	}
}

func TestSetLock(t *testing.T) {
	const bind = "/run/cortex/mount-lock/tank-uuid"
	cases := []struct {
		given, when, then string
		uuid              string
		on                bool
		found             map[string]string
		failOn            string
		wantErr           error
		wantRan           []string
		wantRunError      string
		wantSaved         bool
	}{
		{"an unmounted pool with empty folders in its mount point", "the lock is turned on", "they go and the folder is locked",
			"off-uuid", true, map[string]string{"/mnt/off": "d /mnt/off/Downloads\n"}, "", nil,
			[]string{"find /mnt/off -mindepth 1 -printf %y %p\\n", "find /mnt/off -mindepth 1 -depth -type d -empty -delete", "chattr +i /mnt/off"},
			"", true},
		{"a mounted pool", "the lock is turned on", "its hidden folder is locked through a private view, closed after",
			"tank-uuid", true, map[string]string{bind + "/mnt/tank": ""}, "", nil,
			[]string{"findmnt -n -o TARGET --target /mnt", "mkdir -p " + bind, "mount --bind / " + bind,
				"find " + bind + "/mnt/tank -mindepth 1 -printf %y %p\\n", "chattr +i " + bind + "/mnt/tank",
				"umount " + bind, "rmdir " + bind},
			"", true},
		{"a mounted pool hiding files in its mount point", "the lock is turned on", "it is refused, the view still closed",
			"tank-uuid", true, map[string]string{bind + "/mnt/tank": "f " + bind + "/mnt/tank/old.iso\n"}, "", nil,
			[]string{"findmnt -n -o TARGET --target /mnt", "mkdir -p " + bind, "mount --bind / " + bind,
				"find " + bind + "/mnt/tank -mindepth 1 -printf %y %p\\n", "umount " + bind, "rmdir " + bind},
			"1 file(s) sit under the mounted pool at /mnt/tank", false},
		{"a mounted pool", "the flag cannot be set", "the error shows and the view is still closed",
			"tank-uuid", true, map[string]string{bind + "/mnt/tank": ""}, "chattr", nil,
			[]string{"findmnt -n -o TARGET --target /mnt", "mkdir -p " + bind, "mount --bind / " + bind,
				"find " + bind + "/mnt/tank -mindepth 1 -printf %y %p\\n", "chattr +i " + bind + "/mnt/tank",
				"umount " + bind, "rmdir " + bind},
			"failed", false},
		{"a locked unmounted pool", "the lock is turned off", "the folder is unlocked without a look inside",
			"off-uuid", false, nil, "", nil, []string{"chattr -i /mnt/off"}, "", false},
		{"a pool with no mount point", "the lock is turned on", "it is refused",
			"old-uuid", true, nil, "", ErrInvalid, nil, "", false},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := newWorld()
			w.found = map[string]string{}
			for k, v := range tc.found {
				w.found[k] = strings.ReplaceAll(v, "\\n", "\n")
			}
			w.failOn = tc.failOn
			s := w.svc()
			s.d.Fstab = func(uuid string) string {
				if uuid == "off-uuid" {
					return "/mnt/off"
				}
				return ""
			}
			run := s.d.Run
			s.d.Run = func(ctx context.Context, argv []string) (string, error) {
				out, err := run(ctx, argv)
				if argv[0] == "findmnt" {
					return "/\n", nil
				}
				return out, err
			}
			s.d.LockFile = filepath.Join(t.TempDir(), "locks.json")
			if !tc.on {
				_ = os.WriteFile(s.d.LockFile, []byte(`{"`+tc.uuid+`": true}`), 0o600)
			}
			res, err := s.SetLock(context.Background(), tc.uuid, tc.on)
			if !errors.Is(err, tc.wantErr) && !(err == nil && tc.wantErr == nil) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if !reflect.DeepEqual(w.ran, tc.wantRan) {
				t.Fatalf("ran %q\nwant %q", w.ran, tc.wantRan)
			}
			if tc.wantRunError == "" && res.Error != "" || tc.wantRunError != "" && !strings.Contains(res.Error, tc.wantRunError) {
				t.Fatalf("run error %q, want %q", res.Error, tc.wantRunError)
			}
			locks, _ := s.Locks()
			if tc.wantErr == nil && tc.wantRunError == "" && locks[tc.uuid] != tc.on {
				t.Fatalf("saved lock = %v, want %v", locks[tc.uuid], tc.on)
			}
			if tc.wantSaved != locks[tc.uuid] {
				t.Fatalf("saved %v, want %v", locks[tc.uuid], tc.wantSaved)
			}
		})
	}
}
