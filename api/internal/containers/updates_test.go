package containers

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/detach"
	"cortex/api/lib/docker"
)

func TestUpdateAndBack(t *testing.T) {
	s, ctx := demoService(t), context.Background()
	find := func(name string) types.Container {
		t.Helper()
		for _, c := range s.Data(ctx).Containers {
			if c.Name == name {
				return c
			}
		}
		t.Fatalf("no container %s", name)
		return types.Container{}
	}
	if find("jellyfin").Update {
		t.Fatal("an update nobody looked for")
	}
	if err := s.CheckUpdates(ctx); err != nil {
		t.Fatal(err)
	}
	d := s.Data(ctx)
	if d.UpdatesAt == "" || !find("jellyfin").Update || !find("cloudflared").Update || find("grafana").Update {
		t.Fatalf("updates: %s %v", d.UpdatesAt, d.UpdatesFailed)
	}
	if b := New(s.d).newest(); b.At != d.UpdatesAt {
		t.Fatal("the answer was not kept on disk")
	}
	if _, err := s.UpdateStack(ctx, "media", types.StackUpdate{Services: []string{"jellyfin"}}, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a stack of another tool: %v", err)
	}

	files := types.StackDraft{Name: "tv", Compose: "services:\n  app:\n    image: jellyfin/jellyfin:10.11.4\n    volumes: ['/mnt/pool/apps/tv:/config', '/mnt/pool/media:/media:ro']\n  db:\n    image: redis\n"}
	if _, err := s.Deploy(ctx, files, ""); err != nil {
		t.Fatal(err)
	}
	finish(t, s, "tv")
	if !find("tv-app-1").Update {
		t.Fatal("the stack runs the old image")
	}
	for _, c := range []struct {
		given string
		u     types.StackUpdate
		want  string
	}{
		{"nothing picked", types.StackUpdate{}, "pick what"},
		{"a service it does not have", types.StackUpdate{Services: []string{"x; rm"}}, "not a service"},
		{"a folder it only reads", types.StackUpdate{Services: []string{"app"}, Snapshots: []string{"/mnt/pool/media"}}, "not a btrfs subvolume this stack writes to"},
	} {
		if _, err := s.UpdateStack(ctx, "tv", c.u, ""); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("GIVEN %s: WHEN updated -> THEN %s, got %v", c.given, c.want, err)
		}
	}
	run := func(j types.StackJob, err error) []string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		end, lines := finish(t, s, "tv")
		if end.State != "done" {
			t.Fatalf("%+v %v", end, lines)
		}
		return lines
	}
	back := func() []string {
		for _, st := range s.Data(ctx).Stacks {
			if st.Name == "tv" {
				if st.Outside {
					t.Fatal("what Cortex updated counts as another tool's")
				}
				return st.Back
			}
		}
		return nil
	}
	if len(back()) != 0 {
		t.Fatal("something to go back to before any update")
	}
	lines := run(s.UpdateStack(ctx, "tv", types.StackUpdate{Services: []string{"app"}, Snapshots: []string{"/mnt/pool/apps"}}, ""))
	if lines[0] != "Snapshot of /mnt/pool/apps" || find("tv-app-1").Update || !slices.Equal(back(), []string{"app"}) {
		t.Fatalf("after the update: %v, back %v", lines, back())
	}
	run(s.GoBack(ctx, "tv", "", ""))
	if !find("tv-app-1").Update || len(back()) != 0 {
		t.Fatalf("after going back: back %v", back())
	}
	if h, _ := s.History("tv"); len(h.Versions) != 3 || h.Versions[0].Action != "back" {
		t.Fatalf("history %+v", h)
	}
}

func TestRegistryAuth(t *testing.T) {
	v := registryConfig{Auths: map[string]registryLogin{hubServer: {Auth: base64.StdEncoding.EncodeToString([]byte("me:pw"))}, "ghcr.io": {Token: "tok"}}}
	for _, c := range []struct{ ref, want string }{
		{"nginx:1", `{"password":"pw","serveraddress":"https://index.docker.io/v1/","username":"me"}`},
		{"docker.io/library/nginx", `{"password":"pw","serveraddress":"https://index.docker.io/v1/","username":"me"}`},
		{"owner/app", `{"password":"pw","serveraddress":"https://index.docker.io/v1/","username":"me"}`},
		{"ghcr.io/owner/app:2", `{"identitytoken":"tok","serveraddress":"ghcr.io"}`},
		{"localhost:5000/app", ``},
	} {
		got, _ := base64.URLEncoding.DecodeString(v.auth(c.ref))
		if string(got) != c.want {
			t.Errorf("GIVEN %s: WHEN its login is looked up -> THEN %s, got %s", c.ref, c.want, got)
		}
	}
}

func TestCrashes(t *testing.T) {
	start := time.Now()
	for _, c := range []struct {
		given  string
		counts []int // one a minute
		loop   int
		began  int // readings that began a loop
	}{
		{"one restart", []int{0, 1, 1}, 0, 0},
		{"a restart a minute", []int{4, 5, 6, 7, 8}, 4, 1},
		{"many from long ago", []int{90, 90, 90}, 0, 0},
		{"started by hand between", []int{5, 6, 0, 1}, 0, 0},
		{"a loop that ended", []int{0, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3}, 0, 1},
	} {
		v, began := crashes{}, 0
		for i, n := range c.counts {
			if v.add(start.Add(time.Duration(i)*time.Minute), n) {
				began++
			}
		}
		if v.loop != c.loop || began != c.began {
			t.Errorf("GIVEN %s: WHEN counted -> THEN %d restarts, %d loops, got %d, %d", c.given, c.loop, c.began, v.loop, began)
		}
	}
}

// The script runs against a btrfs that only makes and removes folders.
func TestSnapshotScript(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	_ = os.Mkdir(bin, 0o755)
	_ = os.WriteFile(filepath.Join(bin, "btrfs"), []byte("#!/bin/sh\ncase $2 in snapshot) [ -d \"$4\" ] && mkdir \"$5\";; delete) rmdir \"$3\";; esac\n"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	src, to := filepath.Join(dir, "my pool", "apps"), filepath.Join(dir, "my pool", beforeDeploy, "tv")
	_ = os.MkdirAll(src, 0o755)
	_ = os.MkdirAll(filepath.Join(to, "apps-mine"), 0o755)
	run := func(src, stamp string) (string, error) {
		out, err := exec.Command("sh", "-c", snapshotScript, "sh", "1", stamp, src, to, "apps", "echo", "then", "a b").CombinedOutput()
		return string(out), err
	}
	for i := range 7 {
		if out, err := run(src, time.Date(2026, 1, i+1, 0, 0, 0, 0, time.UTC).Format(snapshotStamp)); err != nil || !strings.HasSuffix(out, "then a b\n") {
			t.Fatalf("%v %s", err, out)
		}
	}
	list, _ := os.ReadDir(to)
	var got []string
	for _, e := range list {
		got = append(got, e.Name())
	}
	if len(got) != 6 || got[0] != "apps-2026-01-03_00-00-00" || got[5] != "apps-mine" {
		t.Fatalf("kept %v", got)
	}
	if out, err := run(src+"-gone", "x"); err == nil || strings.Contains(out, "then") {
		t.Fatalf("went on after a failed snapshot: %s", out)
	}
}

// On the developer's engine: a tag that points at an older image here than
// at its registry is updated, taken back, and a crash loop is seen.
func TestRealUpdate(t *testing.T) {
	s, run := realDocker(t)
	s.d.Runner = &detach.Runner{Dir: filepath.Join(t.TempDir(), "run"), Poll: 50 * time.Millisecond}
	ctx := context.Background()
	const ref, stack = "busybox:1.36.0-uclibc", "cortex-test-update"
	if exec.Command("docker", "-H", "unix://"+os.Getenv("DOCKER_TEST_SOCKET"), "image", "inspect", ref).Run() == nil {
		t.Skip(ref + " is on this machine already")
	}
	quiet := func(args ...string) {
		_ = exec.Command("docker", append([]string{"-H", "unix://" + os.Getenv("DOCKER_TEST_SOCKET")}, args...)...).Run()
	}
	t.Cleanup(func() {
		quiet("rm", "-f", "cortex-test-crash", "cortex-test-seed", stack+"-app-1")
		quiet("network", "rm", stack+"_default")
		quiet("rmi", "-f", ref, keptTag(stack, "app"), "cortex-test-old")
	})
	run("run", "--name", "cortex-test-seed", ref, "true")
	fresh := run("image", "inspect", "-f", "{{.Id}}", ref)
	digest, err := s.d.Client.RemoteDigest(ctx, ref, "")
	if err != nil || !strings.Contains(run("image", "inspect", "-f", "{{.RepoDigests}}", ref), digest) {
		t.Fatalf("the registry says %s %v", digest, err)
	}
	old := run("commit", "cortex-test-seed", "cortex-test-old")
	run("tag", "cortex-test-old", ref)
	if _, err := s.Deploy(ctx, types.StackDraft{Name: stack, Compose: "services:\n  app:\n    image: " + ref + "\n    command: sleep 600\n    stop_grace_period: 0s\n"}, ""); err != nil {
		t.Fatal(err)
	}
	uses := func() string { return run("inspect", "-f", "{{.Image}}", stack+"-app-1") }
	done := func(j types.StackJob, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if j, lines := finish(t, s, stack); j.State != "done" {
			t.Fatalf("%+v %v", j, lines)
		}
	}
	if j, lines := finish(t, s, stack); j.State != "done" || uses() != old {
		t.Fatalf("%+v %v", j, lines)
	}
	done(s.UpdateStack(ctx, stack, types.StackUpdate{Services: []string{"app"}}, ""))
	if uses() != fresh {
		t.Fatalf("after the update it runs %s, want %s", uses(), fresh)
	}
	done(s.GoBack(ctx, stack, "", ""))
	if uses() != old {
		t.Fatalf("after going back it runs %s, want %s", uses(), old)
	}

	id := run("run", "-d", "--name", "cortex-test-crash", "--restart", "always", ref, "sh", "-c", "exit 3")
	time.Sleep(200 * time.Millisecond)
	for i := range 2 {
		list, err := s.d.Client.Containers(ctx)
		if err != nil {
			t.Fatal(err)
		}
		s.countCrashes(ctx, slices.DeleteFunc(list, func(c docker.Container) bool { return c.ID != id }), time.Now())
		if i == 0 {
			time.Sleep(8 * time.Second)
		}
	}
	if v := s.looping(types.Container{ID: id}); !strings.Contains(v, "Keeps crashing") {
		t.Fatalf("a loop was not seen: %q", v)
	}
	if a := s.Activity("cortex-test-crash", ""); len(a.Events) != 1 || !strings.Contains(a.Events[0].Error, "exit code 3") {
		t.Fatalf("activity %+v", a)
	}
}
