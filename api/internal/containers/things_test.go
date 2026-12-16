package containers

import (
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/detach"
)

func TestThings(t *testing.T) {
	s := demoService(t)
	s.d.Host.Addresses = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("10.0.0.2")} }
	ctx := t.Context()
	img := func(ref string) string { return "sha256:" + demoID(ref) }
	long := strings.Repeat("x", 300)
	for _, c := range []struct {
		given, when string
		do          func() error
		want        string // "": it is done
	}{
		{"an image a container uses", "removed", func() error { return s.RemoveImage(ctx, img("grafana/grafana:12.4.0"), "t") }, "grafana uses it"},
		{"an image of a stopped container", "removed", func() error { return s.RemoveImage(ctx, img("alpine:3.23"), "t") }, "media-migrate uses it"},
		{"an unused image", "removed", func() error { return s.RemoveImage(ctx, img("jellyfin/jellyfin:10.10.7"), "t") }, ""},
		{"an image with no name", "removed", func() error { return s.RemoveImage(ctx, img("untagged"), "t") }, ""},
		{"an image that is gone", "removed", func() error { return s.RemoveImage(ctx, img("untagged"), "t") }, "not found"},
		{"a path in the place of an id", "removed", func() error { return s.RemoveImage(ctx, "../volumes/x", "t") }, "not found"},
		{"a volume a container has", "removed", func() error { return s.RemoveVolume(ctx, "monitoring_db", DeleteWord, "t") }, "monitoring-db uses it"},
		{"an unused volume", "removed without the word", func() error { return s.RemoveVolume(ctx, "old_wiki", "", "t") }, "type delete"},
		{"an unused volume", "removed with it", func() error { return s.RemoveVolume(ctx, "old_wiki", DeleteWord, "t") }, ""},
		{"a new name", "a volume is made", func() error { return s.CreateVolume(ctx, "new", "t") }, ""},
		{"a name in use", "a volume is made", func() error { return s.CreateVolume(ctx, "new", "t") }, "exists"},
		{"a bad name", "a volume is made", func() error { return s.CreateVolume(ctx, "a/b", "t") }, "a name has"},
		{"Docker's own network", "removed", func() error { return s.RemoveNetwork(ctx, demoID("bridge"), "t") }, "Docker needs"},
		{"a network in use", "removed", func() error { return s.RemoveNetwork(ctx, demoID("media_default"), "t") }, "uses it"},
		{"an unused network", "removed", func() error { return s.RemoveNetwork(ctx, demoID("wiki_default"), "t") }, ""},
		{"a subnet over the server's own", "a network is made", func() error {
			return s.CreateNetwork(ctx, types.ContainerNetworkDraft{Name: "lan", Subnet: "10.0.0.0/24"}, "t")
		}, "where this server is"},
		{"an address for a subnet", "a network is made", func() error {
			return s.CreateNetwork(ctx, types.ContainerNetworkDraft{Name: "lan", Subnet: "10.0.0.5/24"}, "t")
		}, "a subnet is like"},
		{"a free subnet", "a network is made", func() error {
			return s.CreateNetwork(ctx, types.ContainerNetworkDraft{Name: "lan", Subnet: "172.30.0.0/24"}, "t")
		}, ""},
		{"a flag for an image", "pulled", func() error { _, err := s.Pull(ctx, "--all-tags", "t"); return err }, "an image is named"},
		{"a very long name", "a volume is made", func() error { return s.CreateVolume(ctx, long, "t") }, "a name has"},
	} {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.want, func(t *testing.T) {
			err := c.do()
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestPull(t *testing.T) {
	s := demoService(t)
	for _, c := range []struct{ given, ref, job, state, text string }{
		{"a name with no tag", "redis", "redis:latest", "done", "Downloaded newer image"},
		{"a private registry's", "10.0.0.2:5000/app", "10.0.0.2:5000/app:latest", "done", "Downloaded"},
		{"one nobody has", "missing:1", "missing:1", "failed", "pull access denied"},
	} {
		t.Run("GIVEN "+c.given+": WHEN pulled -> THEN "+c.state, func(t *testing.T) {
			j, err := s.Pull(t.Context(), c.ref, "t")
			if err != nil || j.Stack != c.job {
				t.Fatalf("%+v %v", j, err)
			}
			end, lines := finish(t, s, j.Stack)
			if end.State != c.state || !strings.Contains(strings.Join(lines, "\n")+end.Error, c.text) {
				t.Fatalf("%+v %v", end, lines)
			}
		})
	}
}

func TestRegistries(t *testing.T) {
	s := demoService(t)
	file := filepath.Join(s.registryDir(), registryFile)
	if err := s.AddRegistry(t.Context(), types.RegistryLogin{Host: "ghcr.io", User: "me", Password: "wrong-pass"}, "t"); err == nil {
		t.Fatal("a refused login was kept")
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("a file for a refused login")
	}
	for _, host := range []string{"https://GHCR.io/", "docker.io"} {
		if err := s.AddRegistry(t.Context(), types.RegistryLogin{Host: host, User: "me", Password: "demo"}, "t"); err != nil {
			t.Fatal(err)
		}
	}
	st, err := os.Stat(file)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}
	b, _ := os.ReadFile(file)
	if !strings.Contains(string(b), hubServer) {
		t.Errorf("Docker Hub under another name: %s", b)
	}
	got, _ := s.Registries()
	if want := []types.ContainerRegistry{{Host: "docker.io", User: "me"}, {Host: "ghcr.io", User: "me"}}; !slices.Equal(got.Registries, want) {
		t.Errorf("%+v", got)
	}
	if argv := s.docker("pull", "x"); !slices.Contains(argv, "DOCKER_CONFIG="+s.registryDir()) {
		t.Errorf("not used: %v", argv)
	}
	if err := s.RemoveRegistry("docker.io", "t"); err != nil {
		t.Error(err)
	}
	if err := s.RemoveRegistry("docker.io", "t"); !errors.Is(err, ErrNotFound) {
		t.Errorf("removed twice: %v", err)
	}
	log, _ := os.ReadFile(filepath.Join(s.d.Dir, auditFile))
	if strings.Contains(string(log), "demo") || strings.Contains(string(log), "wrong-pass") {
		t.Errorf("a password in the log: %s", log)
	}
}

// TestRealThings makes and removes one of each on a real engine, and checks
// the lists against the Docker CLI.
func TestRealThings(t *testing.T) {
	s, run := realDocker(t)
	s.d.Runner = &detach.Runner{Dir: filepath.Join(t.TempDir(), "run"), Poll: 50 * time.Millisecond}
	const box, vol, net, ref = "cortex-test-things", "cortex-test-vol", "cortex-test-net", "busybox:1.36.0-uclibc"
	if exec.Command("docker", "image", "inspect", ref).Run() == nil {
		t.Skip(ref + " is here already, so it is not this test's to remove")
	}
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", box).Run()
		_ = exec.Command("docker", "volume", "rm", vol).Run()
		_ = exec.Command("docker", "network", "rm", net).Run()
		_ = exec.Command("docker", "rmi", ref).Run()
	})
	ctx := t.Context()
	if _, err := s.Pull(ctx, ref, "t"); err != nil {
		t.Fatal(err)
	}
	if j, lines := finish(t, s, ref); j.State != "done" {
		t.Fatalf("%+v %v", j, lines)
	}
	if err := errors.Join(s.CreateVolume(ctx, vol, "t"), s.CreateNetwork(ctx, types.ContainerNetworkDraft{Name: net, Internal: true}, "t")); err != nil {
		t.Fatal(err)
	}
	run("run", "-d", "--name", box, "-v", vol+":/v", "--network", net, ref, "sleep", "300")

	count := func(args ...string) int { return len(strings.Fields(run(args...))) }
	imgs, err := s.Images(ctx)
	if n := count("images", "-q", "--no-trunc"); err != nil || len(imgs.Images) > n {
		t.Errorf("%d images, the CLI has %d (%v)", len(imgs.Images), n, err)
	}
	vols, err := s.Volumes(ctx)
	if n := count("volume", "ls", "-q"); err != nil || len(vols.Volumes) != n {
		t.Errorf("%d volumes, the CLI has %d (%v)", len(vols.Volumes), n, err)
	}
	nets, err := s.Networks(ctx)
	if n := count("network", "ls", "-q"); err != nil || len(nets.Networks) != n {
		t.Errorf("%d networks, the CLI has %d (%v)", len(nets.Networks), n, err)
	}
	img := imgs.Images[slices.IndexFunc(imgs.Images, func(i types.ContainerImage) bool { return slices.Contains(i.Tags, ref) })]
	lan := nets.Networks[slices.IndexFunc(nets.Networks, func(n types.ContainerNetworkInfo) bool { return n.Name == net })]
	if !lan.Internal || len(lan.Subnets) == 0 || !slices.Equal(lan.UsedBy, []string{box}) || !slices.Equal(img.UsedBy, []string{box}) || img.Size == 0 {
		t.Errorf("%+v %+v", lan, img)
	}
	if v, err := s.VolumeSizes(ctx); err != nil || len(v.Sizes) == 0 {
		t.Errorf("sizes %v %v", v, err)
	}
	gone := func() []error {
		return []error{s.RemoveImage(ctx, img.ID, "t"), s.RemoveVolume(ctx, vol, DeleteWord, "t"), s.RemoveNetwork(ctx, lan.ID, "t")}
	}
	for _, err := range gone() {
		if err == nil || !strings.Contains(err.Error(), box+" uses it") {
			t.Errorf("in use: %v", err)
		}
	}
	// Cortex's own check passed over: the engine refuses too.
	if err := s.d.Client.RemoveVolume(ctx, vol); err == nil {
		t.Error("the engine let a volume in use go")
	}
	if err := s.d.Client.RemoveImage(ctx, ref); err == nil {
		t.Error("the engine let an image in use go")
	}
	run("rm", "-f", box)
	if err := errors.Join(gone()...); err != nil {
		t.Error(err)
	}
}
