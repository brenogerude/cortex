package smb

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/samba"
)

// nasShares is the shape of the NAS's real smb.conf: shares on /DATA, a
// symlink to a mount point that no longer exists.
const nasShares = "[global]\n   map to guest = bad user\n" +
	"[Documents]\n   path = /DATA/Documents\n   browseable = Yes\n   read only = No\n   guest ok = No\n   create mask = 0640\n" +
	"[Media]\n   path = /mnt/PROBOX/Media\n   writable = yes\n   public = yes\n   valid users = manager, @family\n"

type fakeInfo struct{ dir bool }

func (f fakeInfo) Name() string       { return "" }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) Mode() fs.FileMode  { return 0 }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.dir }
func (f fakeInfo) Sys() any           { return nil }

// fsHost adds a fake filesystem to host: dirs are directories, files are
// plain files, links map a symlink to its target.
func fsHost(h *host) Deps {
	dirs := map[string]bool{"/mnt/PROBOX": true, "/mnt/PROBOX/Documents": true, "/mnt/PROBOX/Media": true, "/mnt/BACKUP": true, "/etc": true, "/etc/samba": true, "/srv/cortex": true}
	files := map[string]bool{"/mnt/PROBOX/notes.txt": true}
	links := map[string]string{"/DATA": "/mnt/NAS_TOSH_RD1", "/mnt/PROBOX/etc-link": "/etc"}
	d := h.deps()
	d.EvalSymlinks = func(p string) (string, error) {
		for from, to := range links {
			if p == from || strings.HasPrefix(p, from+"/") {
				p = to + strings.TrimPrefix(p, from)
			}
		}
		if dirs[p] || files[p] {
			return p, nil
		}
		return "", &fs.PathError{Op: "lstat", Path: p, Err: os.ErrNotExist}
	}
	d.Stat = func(p string) (os.FileInfo, error) {
		if dirs[p] || files[p] {
			return fakeInfo{dir: dirs[p]}, nil
		}
		return nil, os.ErrNotExist
	}
	d.Roots = func(context.Context) []string { return []string{"/mnt/PROBOX", "/mnt/BACKUP"} }
	return d
}

func sharesHost() *host {
	h := newHost()
	h.files["/etc/samba/smb.conf"] = nasShares
	return h
}

func TestSharesList(t *testing.T) {
	h := sharesHost()
	got, err := New(fsHost(h)).Shares(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []types.Share{
		{
			Name: "Documents", Path: "/DATA/Documents", Enabled: true, ReadOnly: false, Browseable: true, GuestOK: false,
			ValidUsers: []string{}, Custom: []types.ShareParam{{Key: "create mask", Value: "0640"}},
			PathProblem: "does not exist", Suggested: "/mnt/PROBOX/Documents",
		},
		{
			Name: "Media", Path: "/mnt/PROBOX/Media", Enabled: true, ReadOnly: false, Browseable: true, GuestOK: true,
			ValidUsers: []string{"manager", "@family"}, Custom: []types.ShareParam{}, PathOK: true,
		},
	}
	if !reflect.DeepEqual(got.Shares, want) {
		t.Fatalf("GIVEN the NAS shares: WHEN listed -> THEN aliases mapped and the dangling /DATA path flagged with a fix\n got %+v\nwant %+v", got.Shares, want)
	}
	if !reflect.DeepEqual(got.Roots, []string{"/mnt/PROBOX", "/mnt/BACKUP"}) {
		t.Fatalf("roots = %v", got.Roots)
	}
}

func TestSaveShare(t *testing.T) {
	media := types.Share{Name: "Media", Path: "/mnt/PROBOX/Media", Enabled: true, Browseable: true, GuestOK: true, ValidUsers: []string{"manager", "@family"}}
	with := func(base types.Share, f func(s *types.Share)) types.Share { f(&base); return base }
	cases := []struct {
		given, when string
		old         string
		share       types.Share
		errIs       error
		errText     string
		wantNames   []string
		section     string            // section to inspect after a write
		wantParams  map[string]string // canonical key -> value in that section
		absentKeys  []string
		untouched   string // a section whose lines must stay byte-identical
	}{
		{
			given: "Documents on a dangling path", when: "repointed to the pool and made read-only",
			old: "Documents",
			share: types.Share{Name: "Documents", Path: "/mnt/PROBOX/Documents", Enabled: true, ReadOnly: true, Browseable: true,
				Custom: []types.ShareParam{{Key: "create mask", Value: "0640"}}},
			wantNames: []string{"Documents", "Media"}, section: "Documents",
			wantParams: map[string]string{"path": "/mnt/PROBOX/Documents", "read only": "yes", "browseable": "yes", "guest ok": "no", "create mask": "0640"},
			untouched:  "[Media]\n   path = /mnt/PROBOX/Media\n   writable = yes\n   public = yes\n   valid users = manager, @family\n",
		},
		{
			given: "Media using alias keys", when: "made read-only and its custom list emptied",
			old: "Media", share: with(media, func(s *types.Share) { s.ReadOnly = true; s.ValidUsers = nil }),
			wantNames: []string{"Documents", "Media"}, section: "Media",
			wantParams: map[string]string{"read only": "yes", "guest ok": "yes"},
			absentKeys: []string{"writeable", "valid users"},
		},
		{
			given: "the NAS", when: "Media is renamed and disabled",
			old: "Media", share: with(media, func(s *types.Share) { s.Name = "Movies"; s.Enabled = false }),
			wantNames: []string{"Documents", "Movies"}, section: "Movies",
			wantParams: map[string]string{"available": "no", "path": "/mnt/PROBOX/Media"},
		},
		{
			given: "the NAS", when: "a new share is created on BACKUP",
			share: types.Share{Name: "Backup", Path: "/mnt/BACKUP", Comment: "Time Machine", Enabled: true, Browseable: false,
				Custom: []types.ShareParam{{Key: "vfs objects", Value: "catia fruit streams_xattr"}, {Key: "Fruit:Time  Machine", Value: "yes"}, {Key: "write list", Value: "%U @admins"}}},
			wantNames: []string{"Documents", "Media", "Backup"}, section: "Backup",
			wantParams: map[string]string{"path": "/mnt/BACKUP", "comment": "Time Machine", "browseable": "no", "read only": "no", "guest ok": "no",
				"vfs objects": "catia fruit streams_xattr", "fruit:time machine": "yes", "write list": "%U @admins"},
			absentKeys: []string{"available", "valid users"},
		},
		{given: "the NAS", when: "a share's path does not exist", share: with(media, func(s *types.Share) { s.Name = "X"; s.Path = "/mnt/PROBOX/Nope" }), errIs: ErrInvalid, errText: "does not exist"},
		{given: "the NAS", when: "a share points at a file", share: with(media, func(s *types.Share) { s.Name = "X"; s.Path = "/mnt/PROBOX/notes.txt" }), errIs: ErrInvalid, errText: "not a directory"},
		{given: "the NAS", when: "a share points into /etc", share: with(media, func(s *types.Share) { s.Name = "X"; s.Path = "/etc/samba" }), errIs: ErrInvalid, errText: "system directory"},
		{given: "the NAS", when: "a share reaches /etc through a symlink", share: with(media, func(s *types.Share) { s.Name = "X"; s.Path = "/mnt/PROBOX/etc-link" }), errIs: ErrInvalid, errText: "system directory"},
		{given: "the NAS", when: "a path is not clean", share: with(media, func(s *types.Share) { s.Name = "X"; s.Path = "/mnt/PROBOX/../PROBOX" }), errIs: ErrInvalid, errText: "absolute path"},
		{given: "the NAS", when: "a new share reuses a name in another case", share: with(media, func(s *types.Share) { s.Name = "documents" }), errIs: ErrInvalid, errText: "already exists"},
		{given: "the NAS", when: "a share is named homes", share: with(media, func(s *types.Share) { s.Name = "homes" }), errIs: ErrInvalid},
		{given: "the NAS", when: "a name injects a section", share: with(media, func(s *types.Share) { s.Name = "X]\n[evil" }), errIs: ErrInvalid},
		{given: "the NAS", when: "a description has a newline", share: with(media, func(s *types.Share) { s.Name = "X"; s.Comment = "a\n[evil]" }), errIs: ErrInvalid},
		{given: "the NAS", when: "a user name has a space trick", share: with(media, func(s *types.Share) { s.Name = "X"; s.ValidUsers = []string{"bob = x"} }), errIs: ErrInvalid},
		{given: "the NAS", when: "a custom parameter runs a command", share: with(media, func(s *types.Share) {
			s.Name = "X"
			s.Custom = []types.ShareParam{{Key: "root preexec", Value: "/bin/sh"}}
		}), errIs: ErrInvalid, errText: "not allowed"},
		{given: "the NAS", when: "a custom parameter forces root", share: with(media, func(s *types.Share) {
			s.Name = "X"
			s.Custom = []types.ShareParam{{Key: "force user", Value: "root"}}
		}), errIs: ErrInvalid, errText: "not allowed"},
		{given: "the NAS", when: "a custom parameter opens guest access", share: with(media, func(s *types.Share) {
			s.Name = "X"
			s.Custom = []types.ShareParam{{Key: "guest ok", Value: "yes"}}
		}), errIs: ErrInvalid, errText: "own field"},
		{given: "the NAS", when: "a custom parameter loads an unsafe vfs module", share: with(media, func(s *types.Share) {
			s.Name = "X"
			s.Custom = []types.ShareParam{{Key: "vfs objects", Value: "fruit full_audit"}}
		}), errIs: ErrInvalid, errText: "vfs module \"full_audit\" is not allowed"},
		{given: "the NAS", when: "a custom parameter includes another file", share: with(media, func(s *types.Share) {
			s.Name = "X"
			s.Custom = []types.ShareParam{{Key: "include", Value: "/etc/passwd"}}
		}), errIs: ErrInvalid, errText: "not allowed"},
		{given: "the NAS", when: "a custom value has a newline", share: with(media, func(s *types.Share) {
			s.Name = "X"
			s.Custom = []types.ShareParam{{Key: "veto files", Value: "/a/\n[evil]"}}
		}), errIs: ErrInvalid, errText: "one line"},
		{given: "the NAS", when: "a custom value uses a % other than %U or %G", share: with(media, func(s *types.Share) {
			s.Name = "X"
			s.Custom = []types.ShareParam{{Key: "write list", Value: "%H"}}
		}), errIs: ErrInvalid, errText: "%U"},
		{given: "the NAS", when: "a share is placed under /srv/cortex", share: with(media, func(s *types.Share) { s.Name = "X"; s.Path = "/srv/cortex" }), errIs: ErrInvalid, errText: "system directory"},
		{given: "the NAS", when: "a custom parameter duplicates a field", share: with(media, func(s *types.Share) {
			s.Name = "X"
			s.Custom = []types.ShareParam{{Key: "Read Only", Value: "no"}}
		}), errIs: ErrInvalid, errText: "own field"},
		{given: "the NAS", when: "an unknown share is edited", old: "Ghost", share: media, errIs: ErrNotFound},
		{given: "testparm rejecting the file", when: "a share is created", share: with(media, func(s *types.Share) { s.Name = "X" }),
			errIs: ErrInvalid, errText: "testparm"},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN smb.conf changes only as asked", func(t *testing.T) {
			h := sharesHost()
			if tc.given == "testparm rejecting the file" {
				h.testparm = "Unknown parameter encountered: \"x\"\n"
			}
			_, err := New(fsHost(h)).SaveShare(context.Background(), tc.old, tc.share)
			conf := h.files["/etc/samba/smb.conf"]
			if tc.errIs != nil {
				if !errors.Is(err, tc.errIs) || !strings.Contains(err.Error(), tc.errText) {
					t.Fatalf("err = %v, want %v containing %q", err, tc.errIs, tc.errText)
				}
				if conf != nasShares {
					t.Fatalf("smb.conf changed on a refused request:\n%s", conf)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(samba.Shares(conf), tc.wantNames) {
				t.Fatalf("shares = %v, want %v\n%s", samba.Shares(conf), tc.wantNames, conf)
			}
			if h.files["/etc/samba/smb.conf.cortex.bak"] != nasShares {
				t.Fatal("backup is not the previous file")
			}
			got := map[string]string{}
			for _, sec := range samba.Sections(conf) {
				if sec.Name == tc.section {
					for _, p := range sec.Params {
						got[samba.Canonical(p.Key)] = p.Value
					}
				}
			}
			for k, v := range tc.wantParams {
				if got[k] != v {
					t.Fatalf("[%s] %s = %q, want %q\n%s", tc.section, k, got[k], v, conf)
				}
			}
			for _, k := range tc.absentKeys {
				if _, ok := got[k]; ok {
					t.Fatalf("[%s] %s still set\n%s", tc.section, k, conf)
				}
			}
			if tc.untouched != "" && !strings.Contains(conf, tc.untouched) {
				t.Fatalf("another section changed:\n%s", conf)
			}
			if samba.Global(conf)["map to guest"] != "bad user" {
				t.Fatal("[global] changed")
			}
		})
	}
}

func TestDeleteShare(t *testing.T) {
	cases := []struct {
		given, name string
		errIs       error
		wantNames   []string
	}{
		{given: "the NAS", name: "documents", wantNames: []string{"Media"}},
		{given: "the NAS", name: "Ghost", errIs: ErrNotFound, wantNames: []string{"Documents", "Media"}},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.name+" is deleted -> THEN only that section goes", func(t *testing.T) {
			h := sharesHost()
			_, err := New(fsHost(h)).DeleteShare(context.Background(), tc.name)
			if !errors.Is(err, tc.errIs) {
				t.Fatalf("err = %v, want %v", err, tc.errIs)
			}
			if got := samba.Shares(h.files["/etc/samba/smb.conf"]); !reflect.DeepEqual(got, tc.wantNames) {
				t.Fatalf("shares = %v, want %v", got, tc.wantNames)
			}
		})
	}
}

func TestShareSubvolumes(t *testing.T) {
	media := types.Share{Name: "X", Path: "/mnt/PROBOX/Media", Enabled: true, Browseable: true}
	testCases := []struct {
		given, when, then string
		share             types.Share
		failCreate        bool
		wantCreate        bool // btrfs subvolume create ran
		errText           string
	}{
		{"a missing folder on a pool", "it is shared with Create as subvolume", "the subvolume is made, then the share",
			types.Share{Name: "Films", Path: "/mnt/PROBOX/Films", Enabled: true, CreateSubvolume: true}, false, true, ""},
		{"an existing folder", "it is shared with Create as subvolume", "nothing is created",
			func() types.Share { s := media; s.CreateSubvolume = true; return s }(), false, false, ""},
		{"a missing folder", "it is shared without Create as subvolume", "the share is refused",
			types.Share{Name: "Films", Path: "/mnt/PROBOX/Films", Enabled: true}, false, false, "does not exist"},
		{"a missing parent folder", "a nested path is shared as a new subvolume", "the share is refused",
			types.Share{Name: "Films", Path: "/mnt/PROBOX/a/Films", Enabled: true, CreateSubvolume: true}, false, false, "its parent folder /mnt/PROBOX/a does not exist"},
		{"a parent under /etc", "a new subvolume is asked there", "the share is refused",
			types.Share{Name: "Films", Path: "/etc/samba/Films", Enabled: true, CreateSubvolume: true}, false, false, "system directory"},
		{"btrfs refusing the create", "a missing folder is shared as a subvolume", "the error is returned and smb.conf is untouched",
			types.Share{Name: "Films", Path: "/mnt/PROBOX/Films", Enabled: true, CreateSubvolume: true}, true, true, "Not a Btrfs filesystem"},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			h := sharesHost()
			if tc.failCreate {
				h.fail = map[string]string{"btrfs subvolume": "ERROR: Not a Btrfs filesystem"}
			}
			_, err := New(fsHost(h)).SaveShare(context.Background(), "", tc.share)
			created := strings.Contains(strings.Join(h.ran, "\n"), "btrfs subvolume create "+tc.share.Path)
			if created != tc.wantCreate {
				t.Fatalf("created = %v, want %v (ran %v)", created, tc.wantCreate, h.ran)
			}
			conf := h.files["/etc/samba/smb.conf"]
			if tc.errText != "" {
				if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.errText) || conf != nasShares {
					t.Fatalf("err = %v, want %q; smb.conf changed = %v", err, tc.errText, conf != nasShares)
				}
				return
			}
			if err != nil || !strings.Contains(conf, "["+tc.share.Name+"]") {
				t.Fatalf("err = %v, conf:\n%s", err, conf)
			}
		})
	}

	t.Run("GIVEN Media is a subvolume with a policy: WHEN shares are listed -> THEN both facts show, the dangling share gets neither", func(t *testing.T) {
		d := fsHost(sharesHost())
		d.IsSubvolume = func(p string) (bool, error) { return p == "/mnt/PROBOX/Media", nil }
		d.SnapshotPolicy = func(p string) string {
			if p == "/mnt/PROBOX/Media" {
				return "media-daily"
			}
			return ""
		}
		got, err := New(d).Shares(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		docs, med := got.Shares[0], got.Shares[1]
		if docs.Subvolume || docs.SnapshotPolicy != "" || !med.Subvolume || med.SnapshotPolicy != "media-daily" {
			t.Fatalf("docs = %+v\nmedia = %+v", docs, med)
		}
	})
}
