package smb

import (
	"context"
	"errors"
	"strings"
	"testing"

	"cortex/api/internal/types"
	"cortex/api/lib/samba"
)

const conf = "[global]\n   min protocol = SMB2\n   map to guest = bad user\n   force user = manager\n[Documents]\n   path = /DATA/Documents\n"

const showActive = "Id=smbd.service\nLoadState=loaded\nActiveState=active\nSubState=running\nUnitFileState=enabled\nActiveEnterTimestamp=Sat\n\n" +
	"Id=nmbd.service\nLoadState=loaded\nActiveState=active\nSubState=running\nUnitFileState=enabled\nActiveEnterTimestamp=Sat\n"

const showMissing = "Id=smbd.service\nLoadState=not-found\nActiveState=inactive\nSubState=dead\nUnitFileState=\n\n" +
	"Id=nmbd.service\nLoadState=not-found\nActiveState=inactive\nSubState=dead\nUnitFileState=\n"

// host fakes the NAS: files in a map, every command recorded.
type host struct {
	files    map[string]string
	show     string
	testparm string            // testparm output
	fail     map[string]string // argv[0]+argv[1] -> error output
	ran      []string
}

func (h *host) deps() Deps {
	return Deps{
		ConfPath: "/etc/samba/smb.conf",
		Run: func(_ context.Context, argv []string) (string, error) {
			cmd := strings.Join(argv, " ")
			h.ran = append(h.ran, cmd)
			if out, bad := h.fail[argv[0]+" "+argv[1]]; bad {
				return out, errors.New("exit status 1")
			}
			switch {
			case argv[0] == "systemctl" && argv[1] == "show":
				return h.show, nil
			case argv[0] == "smbd":
				return "Version 4.19.5-Ubuntu", nil
			case argv[0] == "testparm":
				return h.testparm, nil
			}
			return "", nil
		},
		ReadFile: func(p string) ([]byte, error) {
			v, ok := h.files[p]
			if !ok {
				return nil, errors.New("no such file")
			}
			return []byte(v), nil
		},
		WriteFile: func(p string, b []byte) error { h.files[p] = string(b); return nil },
		Remove:    func(p string) error { delete(h.files, p); return nil },
		Hostname:  func() (string, error) { return "nas", nil },
	}
}

func newHost() *host {
	return &host{files: map[string]string{"/etc/samba/smb.conf": conf}, show: showActive, testparm: "Loaded services file OK.\n", fail: map[string]string{}}
}

func TestStatus(t *testing.T) {
	cases := []struct {
		given       string
		setup       func(h *host)
		installed   bool
		running     bool
		shares      int
		minProtocol string
		guest       bool
		errText     string
	}{
		{"the NAS (both daemons up)", func(*host) {}, true, true, 1, "SMB2", true, ""},
		{"samba not installed", func(h *host) { h.show = showMissing }, false, false, 0, "", false, ""},
		{"smb.conf missing", func(h *host) { delete(h.files, "/etc/samba/smb.conf") }, true, true, 0, "", false, "could not read"},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN status read -> THEN it reflects the host", func(t *testing.T) {
			h := newHost()
			tc.setup(h)
			st, err := New(h.deps()).Status(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if st.Installed != tc.installed || st.Running != tc.running || len(st.Shares) != tc.shares ||
				st.Global.MinProtocol != tc.minProtocol || st.Global.GuestAccess != tc.guest || !strings.Contains(st.Error, tc.errText) {
				t.Fatalf("status = %+v", st)
			}
			if st.Defaults.NetbiosName != "NAS" || st.Defaults.ServerString != "Samba 4.19.5-Ubuntu" {
				t.Fatalf("defaults = %+v", st.Defaults)
			}
		})
	}
}

func TestSetGlobal(t *testing.T) {
	base := types.SmbGlobal{MinProtocol: "SMB2", GuestAccess: true}
	with := func(f func(g *types.SmbGlobal)) types.SmbGlobal { g := base; f(&g); return g }
	cases := []struct {
		given, when string
		setup       func(h *host)
		want        types.SmbGlobal
		errIs       error
		written     bool     // smb.conf replaced and backup made
		global      []string // key=value lines expected in the new [global]
		reloads     int
	}{
		{
			given: "the NAS", when: "workgroup and min protocol change",
			want:    with(func(g *types.SmbGlobal) { g.Workgroup = "HOME"; g.MinProtocol = "SMB3" }),
			written: true, global: []string{"workgroup=HOME", "server min protocol=SMB3", "force user=manager"}, reloads: 2,
		},
		{
			given: "the NAS", when: "guest access is turned off",
			want:    with(func(g *types.SmbGlobal) { g.GuestAccess = false }),
			written: true, global: []string{"server min protocol=SMB2"}, reloads: 2,
		},
		{
			given: "the NAS", when: "nothing changes",
			want: base, written: false,
		},
		{
			given: "the NAS", when: "a workgroup has a newline",
			want: with(func(g *types.SmbGlobal) { g.Workgroup = "HOME\n[evil]" }), errIs: ErrInvalid,
		},
		{
			given: "the NAS", when: "the server string has a control character",
			want: with(func(g *types.SmbGlobal) { g.ServerString = "nas\x07" }), errIs: ErrInvalid,
		},
		{
			given: "the NAS", when: "an unknown protocol is asked for",
			want: with(func(g *types.SmbGlobal) { g.MinProtocol = "NT1" }), errIs: ErrInvalid,
		},
		{
			given: "testparm reports an unknown parameter", when: "workgroup changes",
			setup: func(h *host) { h.testparm = "Unknown parameter encountered: \"x\"\n" },
			want:  with(func(g *types.SmbGlobal) { g.Workgroup = "HOME" }), errIs: ErrInvalid,
		},
		{
			given: "samba is not installed", when: "workgroup changes",
			setup: func(h *host) { h.show = showMissing },
			want:  with(func(g *types.SmbGlobal) { g.Workgroup = "HOME" }), errIs: ErrNotInstalled,
		},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN smb.conf is handled safely", func(t *testing.T) {
			h := newHost()
			if tc.setup != nil {
				tc.setup(h)
			}
			_, err := New(h.deps()).SetGlobal(context.Background(), tc.want)
			if tc.errIs != nil {
				if !errors.Is(err, tc.errIs) {
					t.Fatalf("err = %v, want %v", err, tc.errIs)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			newConf := h.files["/etc/samba/smb.conf"]
			_, backedUp := h.files["/etc/samba/smb.conf.cortex.bak"]
			if (newConf != conf) != tc.written || backedUp != tc.written {
				t.Fatalf("written=%v backup=%v, want %v\n%s", newConf != conf, backedUp, tc.written, newConf)
			}
			if _, left := h.files["/etc/samba/smb.conf.cortex.new"]; left {
				t.Fatal("staged file left behind")
			}
			if tc.written && h.files["/etc/samba/smb.conf.cortex.bak"] != conf {
				t.Fatal("backup is not the previous file")
			}
			g := samba.Global(newConf)
			for _, kv := range tc.global {
				k, v, _ := strings.Cut(kv, "=")
				if g[k] != v {
					t.Fatalf("%s = %q, want %q\n%s", k, g[k], v, newConf)
				}
			}
			if tc.written && !tc.want.GuestAccess {
				if _, ok := g["map to guest"]; ok {
					t.Fatalf("map to guest still set\n%s", newConf)
				}
			}
			if samba.Shares(newConf)[0] != "Documents" {
				t.Fatal("share section lost")
			}
			reloads := 0
			for _, c := range h.ran {
				if strings.HasPrefix(c, "smbcontrol ") {
					reloads++
				}
			}
			if reloads != tc.reloads {
				t.Fatalf("reloads = %d, want %d (%v)", reloads, tc.reloads, h.ran)
			}
		})
	}
}

func TestService(t *testing.T) {
	cases := []struct {
		given, unit, action string
		setup               func(h *host)
		errIs               error
		errText             string
		wantCmd             string
	}{
		{given: "the NAS", unit: "smbd", action: "restart", wantCmd: "systemctl restart -- smbd"},
		{given: "the NAS", unit: "nmbd", action: "stop", wantCmd: "systemctl stop -- nmbd"},
		{given: "the NAS", unit: "nmbd", action: "disable", wantCmd: "systemctl disable -- nmbd"},
		{given: "the NAS", unit: "smbd", action: "enable", wantCmd: "systemctl enable -- smbd"},
		{given: "the NAS", unit: "smbd", action: "mask", errIs: ErrInvalid},
		{given: "the NAS", unit: "smbd", action: "start; reboot", errIs: ErrInvalid},
		{given: "the NAS", unit: "sshd", action: "stop", errIs: ErrInvalid},
		{given: "the NAS", unit: "", action: "stop", errIs: ErrInvalid},
		{given: "samba is not installed", unit: "smbd", action: "start", setup: func(h *host) { h.show = showMissing }, errIs: ErrNotInstalled},
		{given: "systemctl fails", unit: "nmbd", action: "start", setup: func(h *host) { h.fail["systemctl start"] = "Job failed" }, errText: "Job failed", wantCmd: "systemctl start -- nmbd"},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.action+" "+tc.unit+" -> THEN only that whitelisted unit is touched", func(t *testing.T) {
			h := newHost()
			if tc.setup != nil {
				tc.setup(h)
			}
			_, err := New(h.deps()).Service(context.Background(), types.SmbServiceRequest{Unit: tc.unit, Action: tc.action})
			switch {
			case tc.errIs != nil && !errors.Is(err, tc.errIs):
				t.Fatalf("err = %v, want %v", err, tc.errIs)
			case tc.errText != "" && (err == nil || !strings.Contains(err.Error(), tc.errText)):
				t.Fatalf("err = %v, want %q", err, tc.errText)
			case tc.errIs == nil && tc.errText == "" && err != nil:
				t.Fatal(err)
			}
			ran := strings.Join(h.ran, "\n")
			if tc.wantCmd != "" && !strings.Contains(ran, tc.wantCmd) {
				t.Fatalf("ran %v, want %q", h.ran, tc.wantCmd)
			}
			if tc.wantCmd == "" && strings.Contains(ran, "systemctl "+tc.action) {
				t.Fatalf("ran a refused action: %v", h.ran)
			}
			other := "smbd"
			if tc.unit == "smbd" {
				other = "nmbd"
			}
			if strings.Contains(ran, tc.action+" -- "+other) {
				t.Fatalf("touched the other daemon: %v", h.ran)
			}
		})
	}
}
