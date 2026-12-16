package accounts

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
)

// TestRealMachine runs the service on a real Linux, with the real tools. It
// changes accounts, so it only runs inside the throwaway container that
// real_test.sh makes (CORTEX_TEST_CONTAINER=1), as the cortex account.
func TestRealMachine(t *testing.T) {
	if os.Getenv("CORTEX_TEST_CONTAINER") != "1" {
		t.Skip("runs in a throwaway container: api/internal/accounts/real_test.sh")
	}
	if u, err := user.Current(); err != nil || u.Username != "cortex" {
		t.Fatalf("must run as cortex, is %v", u)
	}
	ctx := context.Background()
	s := New(Deps{State: filepath.Join(t.TempDir(), "ssh-revert.json"), Synced: filepath.Join(t.TempDir(), "samba-synced.json"), Confirm: 2 * time.Second})
	must := func(d types.AccountsData, err error) types.AccountsData {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	sh := func(c string) string {
		o, err := exec.Command("sudo", "-n", "sh", "-c", c).CombinedOutput()
		if err != nil {
			return "ERR " + string(o)
		}
		return strings.TrimSpace(string(o))
	}
	expect := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("%s: got %q, want %q", what, got, want)
		}
	}
	d := must(s.Data(ctx, "ana"))
	if a := find(d, "ana"); !a.Admin || !a.Cortex || a.SSH != types.SSHPassword {
		t.Fatalf("ana = %+v", a)
	}

	d = must(s.CreateUser(ctx, "ana", types.NewAccount{Name: "carl", FullName: "Carl", Shell: "/bin/bash", Groups: []string{"sudo", "cortex"},
		Password: "first pass:word", SSH: types.SSHKeyOnly, Keys: keyB}))
	if c := find(d, "carl"); !c.Admin || !c.Cortex || c.SSH != types.SSHKeyOnly || len(c.Keys) != 1 || d.SSH.Pending != nil {
		t.Fatalf("carl = %+v ssh %+v", c, d.SSH)
	}
	expect("the keys file", sh("stat -c '%a %U:%G' /home/carl/.ssh /home/carl/.ssh/authorized_keys"), "700 carl:carl\n600 carl:carl")
	expect("ssh-keygen reads the same key", sh("ssh-keygen -lf /home/carl/.ssh/authorized_keys | cut -d' ' -f2"), find(d, "carl").Keys[0].Fingerprint)
	expect("the password", sh(`printf 'first pass:word\0' | /usr/sbin/unix_chkpwd carl nonull; echo $?`), "0")

	d = must(s.ChangeUser(ctx, "ana", "carl", types.AccountChange{SudoNoPassword: ptr(true)}))
	expect("sudo without a password", sh("sudo -u carl sudo -n id -un"), "root")
	expect("the sudoers file", sh("stat -c '%a %U' /etc/sudoers.d/cortex-nopasswd"), "440 root")
	d = must(s.ChangeUser(ctx, "ana", "carl", types.AccountChange{Groups: &[]string{"cortex"}}))
	if c := find(d, "carl"); c.Admin || c.SudoNoPassword {
		t.Fatalf("carl is still an administrator: %+v", c)
	}
	d = must(s.ChangeUser(ctx, "ana", "carl", types.AccountChange{Groups: &[]string{}, Disabled: ptr(true), Shell: ptr("/bin/sh")}))
	if c := find(d, "carl"); !c.Disabled || len(c.Groups) != 1 || c.Shell != "/bin/sh" {
		t.Fatalf("carl = %+v", c)
	}
	d = must(s.ChangeUser(ctx, "ana", "carl", types.AccountChange{Disabled: ptr(false)}))
	if find(d, "carl").Disabled {
		t.Fatal("carl is still disabled")
	}
	must(s.LockPassword(ctx, "ana", "carl", true))
	d = must(s.LockPassword(ctx, "ana", "carl", false))
	expect("the unlocked password", string(find(d, "carl").Password), "set")

	d = must(s.SetSSH(ctx, "ana", "ana", types.SSHKeyOnly))
	if d.SSH.Pending == nil {
		t.Fatal("taking the password away did not wait")
	}
	time.Sleep(3500 * time.Millisecond)
	d = must(s.Data(ctx, "ana"))
	if d.SSH.Pending != nil || find(d, "ana").SSH != types.SSHPassword {
		t.Fatalf("not reverted: %+v", d.SSH)
	}
	must(s.SetSSH(ctx, "ana", "root", types.SSHOff))
	d = must(s.Confirm(ctx, "ana"))
	expect("root over SSH", string(find(d, "root").SSH), "off")

	d = must(s.RemoveKey(ctx, "ana", "carl", find(d, "carl").Keys[0].Fingerprint))
	if len(find(d, "carl").Keys) != 0 {
		t.Fatal("the key is still there")
	}
	// A link to root's file is followed with carl's rights only.
	sh("ln -sf /root/.ssh/authorized_keys /home/carl/.ssh/authorized_keys; mkdir -p /root/.ssh; echo keep > /root/.ssh/authorized_keys; chown -h carl /home/carl/.ssh/authorized_keys")
	_, _ = s.AddKeys(ctx, "ana", "carl", keyB)
	expect("root's keys", sh("cat /root/.ssh/authorized_keys"), "keep")

	// One password for the account and File Sharing.
	if _, err := s.AddSamba(ctx, "ana", "carl", types.AccountSamba{Password: "wrong"}); err == nil {
		t.Fatal("a wrong password was taken")
	}
	d = must(s.AddSamba(ctx, "ana", "carl", types.AccountSamba{Password: "first pass:word"}))
	if c := find(d, "carl"); !c.Samba || c.SambaStale {
		t.Fatalf("carl = %+v", c)
	}
	smb := func(pass string) string {
		// carl's own folder: an unknown name may still list the shares as a guest.
		return sh("smbclient //localhost/carl -U 'carl%" + pass + "' -c quit >/dev/null 2>&1 && echo in || echo out")
	}
	sh("smbd -D")
	time.Sleep(2 * time.Second)
	expect("the shares with the account's password", smb("first pass:word"), "in")
	d = must(s.SetPassword(ctx, "ana", "carl", "second password"))
	expect("the shares with the new one", smb("second password"), "in")
	expect("the shares with the old one", smb("first pass:word"), "out")
	must(s.LockPassword(ctx, "ana", "carl", true))
	expect("the shares, locked", smb("second password"), "out")
	must(s.LockPassword(ctx, "ana", "carl", false))
	expect("the shares, unlocked", smb("second password"), "in")
	must(s.ChangeUser(ctx, "ana", "carl", types.AccountChange{Disabled: ptr(true)}))
	expect("the shares, disabled", smb("second password"), "out")
	must(s.ChangeUser(ctx, "ana", "carl", types.AccountChange{Disabled: ptr(false)}))
	sh("echo 'carl:from a terminal' | chpasswd")
	if d = must(s.Data(ctx, "ana")); !find(d, "carl").SambaStale {
		t.Fatal("a password changed outside was not noticed")
	}
	d = must(s.AddSamba(ctx, "ana", "carl", types.AccountSamba{Password: "from a terminal"}))
	expect("the shares, synced again", smb("from a terminal"), "in")
	d = must(s.RemoveSamba(ctx, "ana", "carl"))
	expect("the shares, taken away", smb("from a terminal"), "out")
	must(s.AddSamba(ctx, "ana", "carl", types.AccountSamba{Password: "third password", New: true}))
	must(s.CreateGroup(ctx, "ana", types.NewGroup{Name: "photos", Members: []string{"carl", "ana"}}))
	must(s.SetMembers(ctx, "ana", "photos", []string{"ana"}))
	expect("the group", sh("getent group photos | cut -d: -f4"), "ana")
	must(s.DeleteGroup(ctx, "ana", "photos"))

	d = must(s.DeleteUser(ctx, "ana", "carl", true))
	expect("what is left of carl", sh("grep -rl carl /etc/passwd /etc/group /etc/shadow /etc/sudoers.d /etc/ssh; pdbedit -L; ls /home | grep carl; true"), "")
	expect("sshd", sh("sshd -t && echo ok"), "ok")
}
