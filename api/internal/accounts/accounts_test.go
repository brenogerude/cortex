package accounts

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
)

const keyB = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICAfHh0cGxoZGBcWFRQTEhEQDw4NDAsKCQgHBgUEAwIB bob@desk"

func newTest(t *testing.T, setup func(f *FakeHost)) (*FakeHost, *Service) {
	t.Helper()
	f := NewFake()
	f.realTime, f.Time = false, time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	if setup != nil {
		setup(f)
	}
	return f, New(f.Deps())
}

func find(d types.AccountsData, name string) *types.AccountUser {
	for i := range d.Users {
		if d.Users[i].Name == name {
			return &d.Users[i]
		}
	}
	return nil
}

func ptr[T any](v T) *T { return &v }

func rsaKey(t *testing.T, bits int) string {
	t.Helper()
	p := make([]byte, bits/8)
	if _, err := rand.Read(p); err != nil {
		t.Fatal(err)
	}
	p[0] |= 0x80
	k := rsa.PublicKey{N: new(big.Int).SetBytes(p), E: 65537}
	var b []byte
	for _, f := range [][]byte{[]byte("ssh-rsa"), big.NewInt(int64(k.E)).Bytes(), append([]byte{0}, k.N.Bytes()...)} {
		b = binary.BigEndian.AppendUint32(b, uint32(len(f)))
		b = append(b, f...)
	}
	return "ssh-rsa " + base64.StdEncoding.EncodeToString(b) + " old@pc"
}

func TestData(t *testing.T) {
	_, s := newTest(t, nil)
	d, err := s.Data(context.Background(), "ana")
	if err != nil {
		t.Fatal(err)
	}
	testCases := []struct {
		name string
		want types.AccountUser
	}{
		{"root", types.AccountUser{Admin: true, Password: types.PasswordSet, SSH: types.SSHKeyOnly}},
		{"ana", types.AccountUser{Admin: true, Cortex: true, Password: types.PasswordSet, SSH: types.SSHPassword, Self: true}},
		{"bob", types.AccountUser{Password: types.PasswordSet, SSH: types.SSHPassword, Samba: true}},
		{"cortex", types.AccountUser{Admin: true, SudoNoPassword: true, Password: types.PasswordNone, SSH: types.SSHOff, Protected: "Cortex itself runs as it"}},
		{"git", types.AccountUser{Password: types.PasswordNone, SSH: types.SSHOff, System: true, Protected: "it belongs to a package"}},
	}
	for _, tc := range testCases {
		t.Run("GIVEN the fake machine: WHEN "+tc.name+" is read -> THEN its rights are right", func(t *testing.T) {
			u := find(d, tc.name)
			got := types.AccountUser{Admin: u.Admin, SudoNoPassword: u.SudoNoPassword, Cortex: u.Cortex, Password: u.Password, SSH: u.SSH, Samba: u.Samba, System: u.System, Protected: u.Protected, Self: u.Self}
			if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", tc.want) {
				t.Fatalf("got  %+v\nwant %+v", got, tc.want)
			}
		})
	}
	if k := find(d, "ana").Keys; len(k) != 1 || k[0].Comment != "ana@laptop" || k[0].Bits != 256 || !strings.HasPrefix(k[0].Fingerprint, "SHA256:") {
		t.Fatalf("ana's keys = %+v", k)
	}
	if strings.Contains(fmt.Sprintf("%+v", d), "$y$") {
		t.Fatal("a password hash left the reader")
	}
	if !slices.Equal(d.Shells, []string{"/bin/sh", "/bin/bash", "/usr/bin/dash", NoLogin}) {
		t.Fatalf("shells = %v", d.Shells)
	}
}

func TestParseShadow(t *testing.T) {
	now := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	testCases := []struct {
		given, field, expire string
		state                types.PasswordState
		expired              bool
	}{
		{"a hash", "$y$abc", "", types.PasswordSet, false},
		{"a locked hash", "!$y$abc", "", types.PasswordLocked, false},
		{"a bang", "!", "", types.PasswordNone, false},
		{"two bangs", "!!", "", types.PasswordNone, false},
		{"a star", "*", "", types.PasswordNone, false},
		{"a locked star", "!*", "", types.PasswordNone, false},
		{"nothing", "", "", types.PasswordEmpty, false},
		{"an old DES hash", "ab12345678901", "", types.PasswordSet, false},
		{"a past expiry", "$y$abc", "1", types.PasswordSet, true},
		{"a future expiry", "$y$abc", "90000", types.PasswordSet, false},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN read -> THEN its state is told", func(t *testing.T) {
			got := parseShadow("x:"+tc.field+":20000:0:99999:7::"+tc.expire+":", now)["x"]
			if got.state != tc.state || got.expired != tc.expired {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestSudoRights(t *testing.T) {
	const head = "User x may run the following commands on nas:\n"
	testCases := []struct {
		given, out  string
		admin, free bool
	}{
		{"no rule", "User x is not allowed to run sudo on nas.", false, false},
		{"the sudo group", head + "    (ALL : ALL) ALL", true, false},
		{"a rule without a password", head + "    (ALL : ALL) ALL\n    (ALL : ALL) NOPASSWD: ALL", true, true},
		{"one command only", head + "    (root) NOPASSWD: /usr/bin/apt", false, false},
		{"another account's rights", head + "    (backup) ALL", false, false},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN sudo lists it -> THEN the rights are read", func(t *testing.T) {
			if a, f := sudoRights(tc.out); a != tc.admin || f != tc.free {
				t.Fatalf("admin %v, no password %v", a, f)
			}
		})
	}
}

func TestCheckKeys(t *testing.T) {
	testCases := []struct {
		given, text, wantErr string
		want                 int
	}{
		{"one key", keyB + "\n", "", 1},
		{"two keys and a comment", "# mine\n" + keyB + "\r\n\n" + fakeKeyA, "", 2},
		{"a big RSA key", rsaKey(t, 3072), "", 1},
		{"a small RSA key", rsaKey(t, 1024), "1024 bits", 0},
		{"a private key", "-----BEGIN OPENSSH PRIVATE KEY-----\nabc", "private key", 0},
		{"a PuTTY file", "PuTTY-User-Key-File-3: ssh-ed25519\n", "private key", 0},
		{"an SSH2 file", "---- BEGIN SSH2 PUBLIC KEY ----", "SSH2 format", 0},
		{"a DSA key", "ssh-dss AAAA x", "too weak", 0},
		{"a type that does not match its data", strings.Replace(keyB, "ssh-ed25519", "ssh-rsa", 1), "not an SSH public key", 0},
		{"a cut key", keyB[:40], "not an SSH public key", 0},
		{"a key with options", `command="/bin/x y" ` + keyB, "options", 0},
		{"a certificate for https", "-----BEGIN CERTIFICATE-----", "not an SSH public key", 0},
		{"nothing", " \n", "no public key", 0},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN it is added -> THEN it is checked", func(t *testing.T) {
			got, err := checkKeys(tc.text)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || len(got) != tc.want {
				t.Fatalf("got %d keys, err %v", len(got), err)
			}
		})
	}
	if k, ok := parseKey(`from="10.0.0.0/8",command="echo \"hi\" there" ` + keyB); !ok || !k.Restricted || k.Comment != "bob@desk" {
		t.Fatalf("a line with options = %+v, %v", k, ok)
	}
}

func TestChanges(t *testing.T) {
	ctx := context.Background()
	new := types.NewAccount{Name: "carl", Shell: "/bin/bash", Password: "long enough", SSH: types.SSHOff}
	with := func(f func(*types.NewAccount)) types.NewAccount { n := new; f(&n); return n }
	type do = func(s *Service) (types.AccountsData, error)
	create := func(n types.NewAccount) do {
		return func(s *Service) (types.AccountsData, error) { return s.CreateUser(ctx, "ana", n) }
	}
	edit := func(name string, c types.AccountChange) do {
		return func(s *Service) (types.AccountsData, error) { return s.ChangeUser(ctx, "ana", name, c) }
	}
	testCases := []struct {
		name    string
		setup   func(f *FakeHost)
		do      do
		wantErr error
		wantMsg string
		check   func(t *testing.T, f *FakeHost, d types.AccountsData)
	}{
		{name: "GIVEN no SSH list: WHEN an account is made without SSH -> THEN the list keeps everyone else and nothing waits", do: create(new),
			check: func(t *testing.T, f *FakeHost, d types.AccountsData) {
				want := sshMarker + "\nAllowUsers ana bob git root\nPermitRootLogin prohibit-password\n\nMatch User root\n  PasswordAuthentication no\n  KbdInteractiveAuthentication no\n\nMatch User ana,bob\n  PasswordAuthentication yes\n"
				if f.Files[fakeSSH] != want {
					t.Fatalf("list:\n%s", f.Files[fakeSSH])
				}
				if c := find(d, "carl"); c.SSH != types.SSHOff || c.Password != types.PasswordSet || d.SSH.Pending != nil || !d.SSH.Managed {
					t.Fatalf("carl = %+v, ssh %+v", c, d.SSH)
				}
			}},
		{name: "GIVEN a full form: WHEN an account is made -> THEN it has its groups and key, and the password went on stdin only",
			do: create(with(func(n *types.NewAccount) {
				n.Groups, n.Keys, n.SSH, n.FullName = []string{"sudo", "cortex"}, keyB, types.SSHKeyOnly, "Carl"
			})),
			check: func(t *testing.T, f *FakeHost, d types.AccountsData) {
				if c := find(d, "carl"); !c.Admin || !c.Cortex || c.SSH != types.SSHKeyOnly || len(c.Keys) != 1 || c.FullName != "Carl" {
					t.Fatalf("carl = %+v", c)
				}
				if strings.Contains(strings.Join(f.Calls, "\n"), "long enough") || !slices.Contains(f.Stdin, "carl:long enough\n") {
					t.Fatalf("calls %q stdin %q", f.Calls, f.Stdin)
				}
			}},
		{name: "GIVEN chpasswd refusing: WHEN an account is made -> THEN nothing of it is left", setup: func(f *FakeHost) { f.FailOn["chpasswd"] = "BAD PASSWORD: it is too simple" },
			do: create(new), wantMsg: "too simple", check: func(t *testing.T, _ *FakeHost, d types.AccountsData) {
				if find(d, "carl") != nil {
					t.Fatal("carl is still there")
				}
			}},
		{name: "GIVEN a taken group name: WHEN an account is made -> THEN refused", do: create(with(func(n *types.NewAccount) { n.Name = "media" })), wantErr: ErrInvalid, wantMsg: "already a group"},
		{name: "GIVEN a name with a space: WHEN made -> THEN refused", do: create(with(func(n *types.NewAccount) { n.Name = "a b" })), wantErr: ErrInvalid},
		{name: "GIVEN a name like an option: WHEN made -> THEN refused", do: create(with(func(n *types.NewAccount) { n.Name = "-r" })), wantErr: ErrInvalid},
		{name: "GIVEN a short password: WHEN made -> THEN refused", do: create(with(func(n *types.NewAccount) { n.Password = "short" })), wantErr: ErrInvalid, wantMsg: "at least 8"},
		{name: "GIVEN a password with a line break: WHEN made -> THEN refused", do: create(with(func(n *types.NewAccount) { n.Password = "12345678\nroot:x" })), wantErr: ErrInvalid, wantMsg: "control"},
		{name: "GIVEN an unknown shell: WHEN made -> THEN refused", do: create(with(func(n *types.NewAccount) { n.Shell = "/tmp/x" })), wantErr: ErrInvalid},
		{name: "GIVEN no login shell: WHEN made with SSH -> THEN refused", do: create(with(func(n *types.NewAccount) { n.Shell, n.SSH = NoLogin, types.SSHPassword })), wantErr: ErrInvalid, wantMsg: "login shell"},

		{name: "GIVEN bob: WHEN made an administrator without a sudo password -> THEN both hold",
			do: edit("bob", types.AccountChange{Groups: &[]string{"media", "sudo"}, SudoNoPassword: ptr(true)}),
			check: func(t *testing.T, f *FakeHost, d types.AccountsData) {
				if b := find(d, "bob"); !b.Admin || !b.SudoNoPassword || !slices.Contains(b.Groups, "media") {
					t.Fatalf("bob = %+v, file %q", b, f.Files[fakeSudo])
				}
			}},
		{name: "GIVEN bob with sudo without a password: WHEN he leaves sudo -> THEN that goes too", setup: func(f *FakeHost) {
			f.Members["sudo"] = append(f.Members["sudo"], "bob")
			f.Files[fakeSudo] = "# x\nbob ALL=(ALL:ALL) NOPASSWD: ALL\n"
		}, do: edit("bob", types.AccountChange{Groups: &[]string{}}), check: func(t *testing.T, f *FakeHost, d types.AccountsData) {
			if _, left := f.Files[fakeSudo]; left || find(d, "bob").Admin {
				t.Fatalf("bob = %+v", find(d, "bob"))
			}
		}},
		{name: "GIVEN one administrator: WHEN she leaves sudo -> THEN refused", do: edit("ana", types.AccountChange{Groups: &[]string{"cortex"}}), wantErr: ErrProtected, wantMsg: "no administrator"},
		{name: "GIVEN the signed-in account: WHEN it leaves Cortex -> THEN refused", do: edit("ana", types.AccountChange{Groups: &[]string{"sudo"}}), wantErr: ErrProtected, wantMsg: "signed in"},
		{name: "GIVEN the signed-in account: WHEN disabled -> THEN refused", do: edit("ana", types.AccountChange{Disabled: ptr(true)}), wantErr: ErrProtected},
		{name: "GIVEN the only Cortex sign-in, asked by the master: WHEN it leaves -> THEN refused",
			do: func(s *Service) (types.AccountsData, error) {
				return s.ChangeUser(ctx, "", "ana", types.AccountChange{Groups: &[]string{"sudo"}})
			}, wantErr: ErrProtected, wantMsg: "sign in to Cortex"},
		{name: "GIVEN bob: WHEN disabled -> THEN his Samba account is too", do: edit("bob", types.AccountChange{Disabled: ptr(true)}), check: func(t *testing.T, f *FakeHost, d types.AccountsData) {
			if !find(d, "bob").Disabled || !slices.Contains(f.Calls, "smbpasswd -d bob") {
				t.Fatalf("calls %q", f.Calls)
			}
		}},
		{name: "GIVEN root: WHEN edited -> THEN refused", do: edit("root", types.AccountChange{FullName: ptr("x")}), wantErr: ErrProtected},
		{name: "GIVEN Cortex's account: WHEN edited -> THEN refused", do: edit("cortex", types.AccountChange{FullName: ptr("x")}), wantErr: ErrProtected},
		{name: "GIVEN nobody by that name: WHEN edited -> THEN not found", do: edit("zed", types.AccountChange{}), wantErr: ErrNotFound},
		{name: "GIVEN a name with a colon: WHEN saved -> THEN refused", do: edit("bob", types.AccountChange{FullName: ptr("a:0:0")}), wantErr: ErrInvalid},

		{name: "GIVEN the last administrator: WHEN her password is locked by the master -> THEN refused",
			do: func(s *Service) (types.AccountsData, error) { return s.LockPassword(ctx, "", "ana", true) }, wantErr: ErrProtected},
		{name: "GIVEN bob: WHEN his password is locked -> THEN it reads locked", do: func(s *Service) (types.AccountsData, error) { return s.LockPassword(ctx, "ana", "bob", true) },
			check: func(t *testing.T, _ *FakeHost, d types.AccountsData) {
				if find(d, "bob").Password != types.PasswordLocked {
					t.Fatal("not locked")
				}
			}},

		{name: "GIVEN bob with a key already: WHEN the same is added -> THEN refused", setup: func(f *FakeHost) { f.Keys["/home/bob/.ssh/authorized_keys"] = keyB },
			do: func(s *Service) (types.AccountsData, error) { return s.AddKeys(ctx, "ana", "bob", keyB) }, wantErr: ErrInvalid, wantMsg: "already"},
		{name: "GIVEN a file without a last line break: WHEN a key is added -> THEN both lines stand", setup: func(f *FakeHost) { f.Keys["/home/bob/.ssh/authorized_keys"] = "# mine\n" + fakeKeyA },
			do: func(s *Service) (types.AccountsData, error) { return s.AddKeys(ctx, "ana", "bob", keyB) }, check: func(t *testing.T, f *FakeHost, _ types.AccountsData) {
				if got := f.Keys["/home/bob/.ssh/authorized_keys"]; got != "# mine\n"+fakeKeyA+"\n"+keyB+"\n" {
					t.Fatalf("file %q", got)
				}
			}},
		{name: "GIVEN ana's key: WHEN removed -> THEN the other lines stay", setup: func(f *FakeHost) {
			f.Keys["/home/ana/.ssh/authorized_keys"] = "# mine\n" + fakeKeyA + "\n" + keyB + "\n"
		},
			do: func(s *Service) (types.AccountsData, error) {
				k, _ := parseKey(fakeKeyA)
				return s.RemoveKey(ctx, "ana", "ana", k.Fingerprint)
			}, check: func(t *testing.T, f *FakeHost, _ types.AccountsData) {
				if got := f.Keys["/home/ana/.ssh/authorized_keys"]; got != "# mine\n"+keyB+"\n" {
					t.Fatalf("file %q", got)
				}
			}},

		{name: "GIVEN bob everywhere: WHEN removed -> THEN nothing names him", setup: func(f *FakeHost) {
			f.Members["sudo"] = append(f.Members["sudo"], "bob")
			f.Files[fakeSudo] = "# x\nbob ALL=(ALL:ALL) NOPASSWD: ALL\n"
			f.Files[fakeSSH] = renderSSH(map[string]types.SSHAccess{"root": types.SSHKeyOnly, "ana": types.SSHPassword, "bob": types.SSHKeyOnly}, nil)
		}, do: func(s *Service) (types.AccountsData, error) { return s.DeleteUser(ctx, "ana", "bob", false) }, check: func(t *testing.T, f *FakeHost, d types.AccountsData) {
			if find(d, "bob") != nil || strings.Contains(f.Files[fakeSSH], "bob") || f.Files[fakeSudo] != "" || f.Samba["bob"] || !slices.Contains(f.Calls, "userdel bob") {
				t.Fatalf("files %v calls %q", f.Files, f.Calls)
			}
		}},
		{name: "GIVEN bob logged in: WHEN removal fails -> THEN his SSH access is back", setup: func(f *FakeHost) {
			f.FailOn["userdel"] = "userdel: user bob is currently used by process 812"
			f.Files[fakeSSH] = renderSSH(map[string]types.SSHAccess{"root": types.SSHKeyOnly, "ana": types.SSHPassword, "bob": types.SSHKeyOnly}, nil)
		}, do: func(s *Service) (types.AccountsData, error) { return s.DeleteUser(ctx, "ana", "bob", true) }, wantMsg: "process 812", check: func(t *testing.T, _ *FakeHost, d types.AccountsData) {
			if find(d, "bob").SSH != types.SSHKeyOnly {
				t.Fatal("bob lost SSH")
			}
		}},
		{name: "GIVEN the signed-in account: WHEN removed -> THEN refused", do: func(s *Service) (types.AccountsData, error) { return s.DeleteUser(ctx, "ana", "ana", false) }, wantErr: ErrProtected},
		{name: "GIVEN a home outside /home: WHEN removed with it -> THEN refused", setup: func(f *FakeHost) { f.user("bob").Home = "/srv" },
			do: func(s *Service) (types.AccountsData, error) { return s.DeleteUser(ctx, "ana", "bob", true) }, wantErr: ErrInvalid, wantMsg: "/srv"},
		{name: "GIVEN a shared home: WHEN removed with it -> THEN refused", setup: func(f *FakeHost) { f.user("ana").Home = "/home/bob/ana" },
			do: func(s *Service) (types.AccountsData, error) { return s.DeleteUser(ctx, "ana", "bob", true) }, wantErr: ErrInvalid, wantMsg: "also uses"},

		{name: "GIVEN a new group: WHEN made with members -> THEN they are in it", do: func(s *Service) (types.AccountsData, error) {
			return s.CreateGroup(ctx, "ana", types.NewGroup{Name: "photos", Members: []string{"ana", "bob"}})
		}, check: func(t *testing.T, f *FakeHost, _ types.AccountsData) {
			if !slices.Equal(f.Members["photos"], []string{"ana", "bob"}) {
				t.Fatalf("members %v", f.Members["photos"])
			}
		}},
		{name: "GIVEN docker with Cortex in it: WHEN emptied -> THEN Cortex stays", do: func(s *Service) (types.AccountsData, error) { return s.SetMembers(ctx, "ana", "docker", nil) },
			check: func(t *testing.T, f *FakeHost, _ types.AccountsData) {
				if !slices.Equal(f.Members["docker"], []string{"cortex"}) {
					t.Fatalf("members %v", f.Members["docker"])
				}
			}},
		{name: "GIVEN the sudo group: WHEN emptied -> THEN refused", do: func(s *Service) (types.AccountsData, error) { return s.SetMembers(ctx, "ana", "sudo", nil) }, wantErr: ErrProtected},
		{name: "GIVEN a package's group: WHEN removed -> THEN refused", do: func(s *Service) (types.AccountsData, error) { return s.DeleteGroup(ctx, "ana", "docker") }, wantErr: ErrProtected},
		{name: "GIVEN bob's own group: WHEN removed -> THEN refused", do: func(s *Service) (types.AccountsData, error) { return s.DeleteGroup(ctx, "ana", "bob") }, wantErr: ErrProtected},
		{name: "GIVEN a plain group: WHEN removed -> THEN gone", do: func(s *Service) (types.AccountsData, error) { return s.DeleteGroup(ctx, "ana", "media") }, check: func(t *testing.T, f *FakeHost, _ types.AccountsData) {
			if _, left := f.Groups["media"]; left {
				t.Fatal("still there")
			}
		}},
		{name: "GIVEN no Samba: WHEN access is given -> THEN refused", setup: func(f *FakeHost) { f.NoSamba = true },
			do: func(s *Service) (types.AccountsData, error) {
				return s.AddSamba(ctx, "ana", "bob", types.AccountSamba{Password: "password"})
			}, wantErr: ErrInvalid, wantMsg: "not installed"},
	}
	addSamba := func(name string, r types.AccountSamba) do {
		return func(s *Service) (types.AccountsData, error) { return s.AddSamba(ctx, "ana", name, r) }
	}
	sambaIs := func(name string, in, stale bool) func(t *testing.T, f *FakeHost, d types.AccountsData) {
		return func(t *testing.T, f *FakeHost, d types.AccountsData) {
			if u := find(d, name); u.Samba != in || u.SambaStale != stale {
				t.Fatalf("samba %v stale %v, calls %q", u.Samba, u.SambaStale, f.Calls)
			}
			if strings.Contains(strings.Join(f.Calls, "\n"), "password\x00") {
				t.Fatal("a password was in a command")
			}
		}
	}
	called := func(want string) func(t *testing.T, f *FakeHost, d types.AccountsData) {
		return func(t *testing.T, f *FakeHost, _ types.AccountsData) {
			if !slices.Contains(f.Calls, want) {
				t.Fatalf("no %q in %q", want, f.Calls)
			}
		}
	}
	testCases = append(testCases, []struct {
		name    string
		setup   func(f *FakeHost)
		do      do
		wantErr error
		wantMsg string
		check   func(t *testing.T, f *FakeHost, d types.AccountsData)
	}{
		{name: "GIVEN ana: WHEN put in File Sharing with her password -> THEN both are the same one", do: addSamba("ana", types.AccountSamba{Password: "password"}), check: sambaIs("ana", true, false)},
		{name: "GIVEN ana: WHEN the password typed is not hers -> THEN refused", do: addSamba("ana", types.AccountSamba{Password: "other one"}), wantErr: ErrInvalid, wantMsg: "not the password", check: sambaIs("ana", false, false)},
		{name: "GIVEN ana: WHEN the password hides a second line -> THEN refused", do: addSamba("ana", types.AccountSamba{Password: "password\nx"}), wantErr: ErrInvalid, wantMsg: "not the password"},
		{name: "GIVEN an account with no password: WHEN put in with a new one -> THEN it gets it for everything", setup: func(f *FakeHost) { f.user("ana").Hash = "!" },
			do: addSamba("ana", types.AccountSamba{Password: "brand new", New: true}), check: func(t *testing.T, f *FakeHost, d types.AccountsData) {
				sambaIs("ana", true, false)(t, f, d)
				if f.user("ana").Hash != "$y$brand new" {
					t.Fatal("the account did not get it")
				}
			}},
		{name: "GIVEN an account with no password: WHEN put in with an old one -> THEN refused", setup: func(f *FakeHost) { f.user("ana").Hash = "!" }, do: addSamba("ana", types.AccountSamba{Password: "password"}), wantErr: ErrInvalid, wantMsg: "new one"},
		{name: "GIVEN bob, whose Samba password was set outside: WHEN read after any change -> THEN it is stale", do: edit("bob", types.AccountChange{FullName: ptr("B")}), check: sambaIs("bob", true, true)},
		{name: "GIVEN bob in File Sharing: WHEN his password changes -> THEN Samba's does too", do: func(s *Service) (types.AccountsData, error) { return s.SetPassword(ctx, "ana", "bob", "long enough") }, check: func(t *testing.T, f *FakeHost, d types.AccountsData) {
			sambaIs("bob", true, false)(t, f, d)
			if !slices.Contains(f.Stdin, "long enough\nlong enough\n") {
				t.Fatalf("stdin %q", f.Stdin)
			}
		}},
		{name: "GIVEN Samba refusing: WHEN bob's password changes -> THEN it says so and stays stale", setup: func(f *FakeHost) { f.FailOn["smbpasswd"] = "Failed to modify entry" },
			do: func(s *Service) (types.AccountsData, error) { return s.SetPassword(ctx, "ana", "bob", "long enough") }, wantMsg: "File Sharing did not take", check: sambaIs("bob", true, true)},
		{name: "GIVEN bob in both: WHEN his password is changed in a terminal -> THEN it is stale", do: func(s *Service) (types.AccountsData, error) {
			if _, err := s.SetPassword(ctx, "ana", "bob", "long enough"); err != nil {
				return types.AccountsData{}, err
			}
			_, _ = s.d.RunInput(ctx, []string{"chpasswd"}, "bob:elsewhere\n")
			return s.Data(ctx, "ana")
		}, check: sambaIs("bob", true, true)},
		{name: "GIVEN bob: WHEN his password is locked -> THEN File Sharing refuses him", do: func(s *Service) (types.AccountsData, error) { return s.LockPassword(ctx, "ana", "bob", true) }, check: called("smbpasswd -d bob")},
		{name: "GIVEN bob locked: WHEN unlocked -> THEN File Sharing takes him again", setup: func(f *FakeHost) { f.user("bob").Hash = "!$y$password" }, do: func(s *Service) (types.AccountsData, error) { return s.LockPassword(ctx, "ana", "bob", false) }, check: called("smbpasswd -e bob")},
		{name: "GIVEN bob: WHEN taken out of File Sharing -> THEN his account stays", do: func(s *Service) (types.AccountsData, error) { return s.RemoveSamba(ctx, "ana", "bob") }, check: sambaIs("bob", false, false)},
		{name: "GIVEN ana: WHEN taken out without being in -> THEN not found", do: func(s *Service) (types.AccountsData, error) { return s.RemoveSamba(ctx, "ana", "ana") }, wantErr: ErrNotFound},
	}...)
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f, s := newTest(t, tc.setup)
			d, err := tc.do(s)
			if (tc.wantErr != nil || tc.wantMsg != "") != (err != nil) {
				t.Fatalf("err = %v", err)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) || err != nil && !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("err = %v, want %v %q", err, tc.wantErr, tc.wantMsg)
			}
			if tc.check != nil {
				tc.check(t, f, d)
			}
		})
	}
}

func TestSSHList(t *testing.T) {
	ctx := context.Background()
	testCases := []struct {
		name    string
		setup   func(f *FakeHost)
		who     string
		access  types.SSHAccess
		then    func(t *testing.T, f *FakeHost, s *Service)
		wantErr string
		waits   bool
		want    types.SSHAccess // of who, at the end
	}{
		{name: "GIVEN bob with SSH: WHEN it is taken away and nobody keeps it -> THEN it is back after 90 s", who: "bob", access: types.SSHOff, waits: true, want: types.SSHPassword,
			then: func(t *testing.T, f *FakeHost, _ *Service) {
				f.Advance(91 * time.Second)
				if _, left := f.Files[fakeSSH]; left || f.Files[fakeWait] != "" {
					t.Fatalf("files %v", f.Files)
				}
			}},
		{name: "GIVEN bob with SSH: WHEN it is taken away and kept -> THEN it stays away", who: "bob", access: types.SSHOff, waits: true, want: types.SSHOff,
			then: func(t *testing.T, f *FakeHost, s *Service) {
				if _, err := s.Confirm(ctx, "ana"); err != nil {
					t.Fatal(err)
				}
				f.Advance(time.Hour)
			}},
		{name: "GIVEN a waiting change: WHEN reverted -> THEN it is back at once", who: "bob", access: types.SSHKeyOnly, waits: true, want: types.SSHPassword,
			then: func(t *testing.T, _ *FakeHost, s *Service) {
				if _, err := s.Revert(ctx, "ana"); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "GIVEN a waiting change: WHEN anything else is asked -> THEN refused", who: "bob", access: types.SSHOff, waits: true, want: types.SSHOff,
			then: func(t *testing.T, _ *FakeHost, s *Service) {
				if _, err := s.DeleteGroup(ctx, "ana", "media"); !errors.Is(err, ErrPending) {
					t.Fatalf("err = %v", err)
				}
			}},
		{name: "GIVEN Cortex stopped while a change waits: WHEN it starts -> THEN the change is undone", who: "bob", access: types.SSHOff, waits: true, want: types.SSHPassword,
			then: func(t *testing.T, f *FakeHost, _ *Service) { New(f.Deps()).Recover(ctx) }},
		{name: "GIVEN root with a key: WHEN a password is allowed too -> THEN at once, nothing waits", who: "root", access: types.SSHPassword, want: types.SSHPassword},
		{name: "GIVEN an sshd_config that skips our file: WHEN changed -> THEN refused and undone", setup: func(f *FakeHost) { f.SSHIgnored = true }, who: "bob", access: types.SSHOff, wantErr: "overrides", want: types.SSHPassword},
		{name: "GIVEN an AllowGroups of the machine's own: WHEN changed -> THEN Cortex leaves it alone", setup: func(f *FakeHost) { f.SSHExtra["allowgroups"] = "bob ana" }, who: "bob", access: types.SSHOff, wantErr: "AllowGroups", want: types.SSHPassword},
		{name: "GIVEN an AllowUsers of the machine's own: WHEN changed -> THEN Cortex leaves it alone", setup: func(f *FakeHost) { f.SSHExtra["allowusers"] = "ana" }, who: "ana", access: types.SSHKeyOnly, wantErr: "AllowUsers", want: types.SSHPassword},
		{name: "GIVEN a reload that fails: WHEN changed -> THEN undone", setup: func(f *FakeHost) { f.FailOn["systemctl reload"] = "Job failed" }, who: "bob", access: types.SSHOff, wantErr: "Job failed", want: types.SSHPassword},
		{name: "GIVEN no SSH server: WHEN changed -> THEN refused", setup: func(f *FakeHost) { f.NoSSH = true }, who: "bob", access: types.SSHKeyOnly, wantErr: "no SSH server", want: types.SSHOff},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f, s := newTest(t, tc.setup)
			d, err := s.SetSSH(ctx, "ana", tc.who, tc.access)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v", err)
				}
				if _, left := f.Files[fakeSSH]; left {
					t.Fatal("the list was left behind")
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if (d.SSH.Pending != nil) != tc.waits {
				t.Fatalf("pending = %+v", d.SSH.Pending)
			}
			if tc.then != nil {
				tc.then(t, f, s)
			}
			d, err = s.Data(ctx, "ana")
			if err != nil {
				t.Fatal(err)
			}
			if got := find(d, tc.who).SSH; got != tc.want {
				t.Fatalf("%s enters with %q, want %q", tc.who, got, tc.want)
			}
			if a := find(d, "git"); a == nil {
				t.Fatal("git vanished")
			}
		})
	}
}

func TestSessionsEnd(t *testing.T) {
	ctx := context.Background()
	both := func(f *FakeHost) { f.Members["cortex"] = []string{"ana", "bob"} }
	testCases := []struct {
		name string
		do   func(s *Service) error
		want []string
	}{
		{"GIVEN bob signs in to Cortex: WHEN he is disabled -> THEN his sessions end", func(s *Service) error {
			_, err := s.ChangeUser(ctx, "ana", "bob", types.AccountChange{Disabled: ptr(true)})
			return err
		}, []string{"bob"}},
		{"GIVEN bob signs in to Cortex: WHEN he gets a new password -> THEN his sessions end", func(s *Service) error {
			_, err := s.SetPassword(ctx, "ana", "bob", "long enough")
			return err
		}, []string{"bob"}},
		{"GIVEN bob signs in to Cortex: WHEN he is removed -> THEN his sessions end", func(s *Service) error {
			_, err := s.DeleteUser(ctx, "ana", "bob", false)
			return err
		}, []string{"bob"}},
		{"GIVEN ana's own password: WHEN she changes it -> THEN the route decides, not the service", func(s *Service) error {
			_, err := s.SetPassword(ctx, "ana", "ana", "long enough")
			return err
		}, nil},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, s := newTest(t, both)
			var got []string
			s.OnRevoke(func(n string) { got = append(got, n) })
			if err := tc.do(s); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("ended %v, want %v", got, tc.want)
			}
		})
	}
}
