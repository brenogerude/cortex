package containers

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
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

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "pipe" {
		os.Exit(Pipe(os.Args[2:])) // started by rsync
	}
	os.Exit(m.Run())
}

func TestWithPaths(t *testing.T) {
	for _, tc := range []struct{ given, then, text, want, err string }{
		{given: "a short volume", then: "only its folder changes", text: "      - /data:/app:ro # keep\n", want: "      - /new dir:/app:ro # keep\n"},
		{given: "quotes", then: "they stay", text: "      - \"/data:/app\"\n", want: "      - \"/new dir:/app\"\n"},
		{given: "a variable", then: "the folder takes its place", text: "      - ${DIR:-/x}/a:/app\n", want: "      - /new dir:/app\n"},
		{given: "a long volume", then: "its source changes", text: "      - type: bind\n        source: /data\n        target: /app\n", want: "      - type: bind\n        source: /new dir\n        target: /app\n"},
		{given: "a list on one line", then: "only its folder changes", text: "      [\"/other:/o\", '/data:/app']\n", want: "      [\"/other:/o\", '/new dir:/app']\n"},
		{given: "a volume that does not move", then: "it stays", text: "      - /other:/o\n      - named:/n\n", want: "      - /other:/o\n      - named:/n\n"},
	} {
		t.Run("GIVEN "+tc.given+": WHEN the folder moves -> THEN "+tc.then, func(t *testing.T) {
			head := "services:\n  a:\n    image: x\n    volumes:\n"
			var m model
			if err := json.Unmarshal([]byte(`{"services":{"a":{"volumes":[{"type":"bind","source":"/data","target":"/app"},{"type":"bind","source":"/other","target":"/o"},{"type":"volume","source":"named","target":"/n"}]}}}`), &m); err != nil {
				t.Fatal(err)
			}
			got, err := withPaths(head+tc.text, m, map[string]string{"/data": "/new dir"})
			if err != nil || got != head+tc.want {
				t.Errorf("%v\n%s", err, got)
			}
		})
	}
}

func TestSomeServicesText(t *testing.T) {
	const stack = `name: app
# all of it
services:
  web: # the page
    image: web
    depends_on:
      - db
      - cache

  db: &db
    image: db
    volumes:
    - data:/db
  cache:
    # small
    image: cache
    profiles:
      - extra
volumes:
  data:
`
	const off = "    profiles: [\"not-here\"] # it stayed on the other machine\n"
	without := func(text string, parts ...string) string {
		for _, p := range parts {
			if !strings.Contains(text, p) {
				t.Fatalf("no %q", p)
			}
			text = strings.Replace(text, p, "", 1)
		}
		return text
	}
	const web, db, cache = "  web: # the page\n    image: web\n    depends_on:\n      - db\n      - cache\n", "  db: &db\n    image: db\n    volumes:\n    - data:/db\n", "  cache:\n    # small\n    image: cache\n    profiles:\n      - extra\n"
	offIn := func(text, head string) string { return strings.Replace(text, head, head+off, 1) }
	noExtra := without(stack, "    profiles:\n      - extra\n")
	for _, tc := range []struct {
		given      string
		move       []string
		gone, left string
	}{
		{"one others wait for", []string{"db"}, offIn(strings.Replace(noExtra, "    # small\n", "    # small\n"+off, 1), "  web: # the page\n"),
			without(stack, db, "      - db\n")},
		{"one that waits for the others", []string{"web"}, offIn(strings.Replace(without(noExtra, "    depends_on:\n      - db\n      - cache\n"), "    # small\n", "    # small\n"+off, 1), "  db: &db\n"),
			without(stack, web)},
		{"two of them", []string{"web", "db"}, strings.Replace(without(noExtra, "      - cache\n"), "    # small\n", "    # small\n"+off, 1),
			without(stack, web, db)},
	} {
		t.Run("GIVEN "+tc.given+": WHEN moved without the rest -> THEN the new file is whole with the rest off, and the old one has only the rest", func(t *testing.T) {
			gone, _, err := onlyServices(stack, []string{"cache", "db", "web"}, tc.move)
			if err != nil || gone != tc.gone {
				t.Errorf("moved: %v\n%s\nwant\n%s", err, gone, tc.gone)
			}
			left := stack
			for _, n := range tc.move {
				if left, err = withoutService(left, n); err != nil {
					t.Fatal(err)
				}
			}
			if left != tc.left {
				t.Errorf("left:\n%s\nwant\n%s", left, tc.left)
			}
		})
	}
	one, _, err := onlyServices("services:\n  a:\n    image: a\n    depends_on: [b, c]\n  b:\n    image: b\n  c:\n    image: c\n", []string{"a", "b", "c"}, []string{"a", "b"})
	if want := "services:\n  a:\n    image: a\n    depends_on:\n      - b\n  b:\n    image: b\n  c:\n" + off + "    image: c\n"; err != nil || one != want {
		t.Errorf("a list on one line: %v\n%s", err, one)
	}
	tied := "services:\n  vpn:\n    image: v\n  dl:\n    image: d\n    network_mode: service:vpn\n  x:\n    image: x\n"
	for _, tc := range []struct {
		move  []string
		says  string // of the one whose network stays
		keeps int    // services that hold one that leaves
	}{{[]string{"vpn"}, "", 1}, {[]string{"dl"}, "dl uses the network of vpn", 0}, {[]string{"vpn", "dl"}, "", 0}, {[]string{"x"}, "", 0}} {
		text, _, err := onlyServices(tied, []string{"dl", "vpn", "x"}, tc.move)
		why, line := loose(text)
		if err != nil || !strings.HasPrefix(why, tc.says) || (why == "") != (tc.says == "") || (line == 0) != (why == "") {
			t.Errorf("%v: %q line %d (%v)", tc.move, why, line, err)
		}
		if line > 0 && !strings.Contains(strings.Split(text, "\n")[line-1], "network_mode") {
			t.Errorf("line %d of\n%s", line, text)
		}
		if text, err = untied(text, tc.move); err != nil {
			t.Error(err)
		}
		if why, _ := loose(text); why != "" {
			t.Errorf("still tied: %s", why)
		}
		if n := len(holds(tied, "vpn", tc.move)); slices.Contains(tc.move, "vpn") && n != tc.keeps {
			t.Errorf("%v: %d hold vpn", tc.move, n)
		}
	}
}

// TestLookSome asks only about what moves, and names what must go along.
func TestLookSome(t *testing.T) {
	s := demoService(t)
	v, err := s.Look(t.Context(), types.MoveWhat{Stack: "media", Services: []string{"jellyfin"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range v.Mounts {
		if !slices.Equal(m.Services, []string{"jellyfin"}) {
			t.Errorf("asks about %s of %v", m.Source, m.Services)
		}
	}
	moves := 0
	for _, o := range v.Services {
		if o.Moves {
			moves++
		}
	}
	if len(v.Services) != 4 || moves != 1 || len(v.Mounts) == 0 || !slices.Equal(v.Containers, []string{"jellyfin"}) || !strings.Contains(v.Compose, "qbittorrent") || strings.Count(v.Compose, awayProfile) != 3 {
		t.Errorf("%+v", v)
	}
	for _, one := range []string{"qbittorrent", "gluetun"} { // one uses the network of the other
		v, err := s.Look(t.Context(), types.MoveWhat{Stack: "media", Services: []string{one}})
		if err != nil || len(v.Services) != 4 || len(v.Mounts) == 0 || v.Compose == "" || slices.ContainsFunc(v.Notes, func(n types.StackNote) bool { return n.Stop }) {
			t.Errorf("only %s: %v %+v", one, err, v)
		}
		c, err := s.MoveCheck(t.Context(), types.MovePlan{Name: "part", Compose: v.Compose, Env: v.Env})
		if err != nil || (c.Error != "") != (one == "qbittorrent") {
			t.Errorf("only %s: %v %q", one, err, c.Error)
		}
	}
}

// TestLeaveTied stops what loses its network too, and starts it again.
func TestLeaveTied(t *testing.T) {
	s := demoService(t)
	ctx := t.Context()
	state := func() map[string]string {
		out := map[string]string{}
		for _, c := range s.Data(ctx).Containers {
			if c.Stack == "media" {
				out[c.Service] = c.State
			}
		}
		return out
	}
	before := state()
	stop := types.MoveStop{ID: "0123456789abcdef", What: types.MoveWhat{Stack: "media", Services: []string{"gluetun"}}, To: "two", Confirm: true}
	if err := s.Leave(ctx, stop, ""); err != nil {
		t.Fatal(err)
	}
	if v := state(); v["gluetun"] == "running" || v["qbittorrent"] == "running" || v["jellyfin"] != before["jellyfin"] {
		t.Errorf("left: %v", v)
	}
	if err := s.Return(ctx, stop.ID, ""); err != nil {
		t.Fatal(err)
	}
	if v := state(); !maps.Equal(v, before) {
		t.Errorf("back: %v, was %v", v, before)
	}
	if err := s.Leave(ctx, stop, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Forget(ctx, stop.ID, ""); err != nil {
		t.Fatal(err)
	}
	v := state()
	if _, there := v["gluetun"]; there || v["qbittorrent"] == "" || v["qbittorrent"] == "running" {
		t.Errorf("gone: %v", v)
	}
}

// TestRealSome has the real Compose read a file with services switched off.
func TestRealSome(t *testing.T) {
	s, _ := realDocker(t)
	const compose = "services:\n  web:\n    image: alpine:3\n    depends_on: [db, cache]\n    volumes: [/tmp/w:/w]\n  db:\n    image: alpine:3\n    volumes: [data:/d]\n    networks: [back]\n  cache:\n    image: alpine:3\nvolumes:\n  data:\nnetworks:\n  back:\n"
	text, _, err := onlyServices(compose, []string{"cache", "db", "web"}, []string{"web", "cache"})
	if err != nil {
		t.Fatal(err)
	}
	dr, err := s.read(t.Context(), types.StackDraft{Name: "cortex-test-some", Compose: text})
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	if len(dr.m.Services) != 2 || len(dr.m.Volumes) != 0 || len(dr.m.Networks) != 1 {
		t.Errorf("%+v\n%s", dr.m, text)
	}
}

func TestMoveCheck(t *testing.T) {
	const compose = "services:\n  app:\n    image: notes/app:1\n    ports: [\"8090:80\"]\n    volumes: [\"/mnt/pool/notes:/data\", \"db:/db\"]\nvolumes:\n  db:\n"
	folder := types.MoveChoice{Source: "/mnt/pool/notes", How: howCopy, Path: "/srv/notes"}
	volume := types.MoveChoice{Source: "/var/lib/docker/volumes/notes_db/_data", Volume: "db", How: howCopy}
	for _, tc := range []struct {
		given string
		edit  func(*types.MovePlan)
		rsync bool
		stop  string // "": it may start
	}{
		{given: "room and free names", rsync: true},
		{given: "a name that is taken", rsync: true, edit: func(p *types.MovePlan) { p.Name = "media" }, stop: "A stack named media is on this machine already"},
		{given: "a port that is taken", rsync: true, edit: func(p *types.MovePlan) { p.Compose = strings.Replace(compose, "8090", "3000", 1) }, stop: "port 3000"},
		{given: "nothing chosen for the folder", rsync: true, edit: func(p *types.MovePlan) { p.Choices[0].How = "" }, stop: "Choose what happens to /mnt/pool/notes."},
		{given: "nothing chosen for the volume", rsync: true, edit: func(p *types.MovePlan) { p.Choices[1].How = "" }, stop: "Choose what happens to the volume db."},
		{given: "a folder that was left out", rsync: true, edit: func(p *types.MovePlan) { p.Choices = p.Choices[1:] }, stop: "/mnt/pool/notes is not in the list"},
		{given: "a folder with files", rsync: true, edit: func(p *types.MovePlan) { p.Choices[0].Path = "/mnt/pool/backup" }, stop: "has files already"},
		{given: "a folder with files that may go", rsync: true, edit: func(p *types.MovePlan) { p.Choices[0].Path, p.Choices[0].Replace = "/mnt/pool/backup", true }},
		{given: "a system folder", rsync: true, edit: func(p *types.MovePlan) { p.Choices[0].Path = "/etc/notes" }, stop: "is a folder of the system"},
		{given: "a way out of a folder", rsync: true, edit: func(p *types.MovePlan) { p.Choices[0].Path = "/srv/../etc" }, stop: "/etc is a folder of the system"},
		{given: "a whole disk's folder", rsync: true, edit: func(p *types.MovePlan) { p.Choices[0].Path = "/mnt" }, stop: "is a folder of the system"},
		{given: "a relative folder", rsync: true, edit: func(p *types.MovePlan) { p.Choices[0].Path = "notes" }, stop: "is not a full path"},
		{given: "a folder that breaks the file", rsync: true, edit: func(p *types.MovePlan) { p.Choices[0].Path = "/srv/a\"b" }, stop: "has a sign that means something"},
		{given: "more than fits", rsync: true, edit: func(p *types.MovePlan) { p.Choices[0].Bytes = 1 << 50 }, stop: "The files need"},
		{given: "a copy and no rsync", stop: "has no rsync"},
		{given: "no copy and no rsync", edit: func(p *types.MovePlan) { p.Choices[0].How, p.Choices[1].How = howPath, howEmpty }},
		{given: "an image nobody has", rsync: true, edit: func(p *types.MovePlan) { p.Compose = strings.Replace(compose, "notes/app:1", "notes/missing:1", 1) }, stop: "cannot be downloaded here"},
	} {
		t.Run("GIVEN "+tc.given+": WHEN checked -> THEN "+map[bool]string{true: "it may start", false: "it says so"}[tc.stop == ""], func(t *testing.T) {
			d := DemoDeps(t.TempDir(), false)
			d.CanCopy = func() bool { return tc.rsync }
			p := types.MovePlan{Name: "notes", Compose: compose, Choices: []types.MoveChoice{folder, volume}}
			if tc.edit != nil {
				tc.edit(&p)
			}
			c, err := New(d).MoveCheck(t.Context(), p)
			if err != nil || c.Error != "" {
				t.Fatal(err, c.Error)
			}
			var stops []string
			for _, n := range c.Notes {
				if n.Stop {
					stops = append(stops, n.Text)
				}
			}
			if got := strings.Join(stops, "\n"); tc.stop == "" && got != "" || !strings.Contains(got, tc.stop) {
				t.Errorf("stops: %s", got)
			}
			if tc.stop == "" && p.Choices[0].Path == "/srv/notes" && p.Choices[0].How == howCopy && !strings.Contains(c.Compose, "\"/srv/notes:/data\"") {
				t.Errorf("the file:\n%s", c.Compose)
			}
		})
	}
}

// TestWithPorts writes the ports of the target, and only where one changed.
func TestWithPorts(t *testing.T) {
	m := model{}
	if err := json.Unmarshal([]byte(`{"services":{
		"dns":{"ports":[{"published":"1000","target":3000,"protocol":"tcp"},{"host_ip":"192.168.1.100","published":"53","target":53,"protocol":"udp"},{"target":9,"protocol":"tcp"}]},
		"web":{"ports":[{"published":"80","target":80,"protocol":"tcp"}]}}}`), &m); err != nil {
		t.Fatal(err)
	}
	const head, web = "services:\n  dns:\n    image: a\n", "    restart: always\n  web:\n    ports: [\"80:80\"] # the site\n"
	const block = "    ports:\n      - 1000:3000 # setup\n      - 192.168.1.100:53:53/udp\n      - 9\n"
	for _, tc := range []struct {
		given, ports, want string
		edit               func([]types.MovePort)
	}{
		{"nothing changed", block, block, func([]types.MovePort) {}},
		{"one is turned off", block, "    ports:\n      - \"1000:3000\"\n      - \"9\"\n", func(l []types.MovePort) { l[1].Off = true }},
		{"one gets another address and number", block, "    ports:\n      - \"1000:3000\"\n      - \"10.0.0.2:5353:53/udp\"\n      - \"9\"\n", func(l []types.MovePort) { l[1].ToAddress, l[1].To = "10.0.0.2", "5353" }},
		{"a list in brackets over lines", "    ports: [\n      \"1000:3000\",\n      \"192.168.1.100:53:53/udp\", \"9\"\n    ]\n", "    ports:\n      - \"1001:3000\"\n      - \"192.168.1.100:53:53/udp\"\n      - \"9\"\n", func(l []types.MovePort) { l[0].To = "1001" }},
	} {
		t.Run("GIVEN "+tc.given+": WHEN written -> THEN the rest of the file is the same", func(t *testing.T) {
			want := m.ports()
			tc.edit(want)
			got, err := withPorts(head+tc.ports+web, m, want)
			if err != nil || got != head+tc.want+web {
				t.Errorf("%v\n%s", err, got)
			}
		})
	}
	all := m.ports()
	for i := range all {
		all[i].Off = true
	}
	if got, err := withPorts("services:\n  web:\n    image: b\n    ports: [\"80:80\"]\n", model{Services: map[string]composeService{"web": m.Services["web"]}}, all); err != nil || strings.Contains(got, "ports") {
		t.Errorf("with every port off: %v\n%s", err, got)
	}
}

// TestPortChoices: what a check says of each port.
func TestPortChoices(t *testing.T) {
	const compose = "services:\n  app:\n    image: notes/app:1\n    ports: [\"3000:80\", \"192.168.77.7:8091:81\"]\n"
	for _, tc := range []struct {
		given string
		edit  func([]types.MovePort)
		want  string // the problems
		stops int
	}{
		{"one that is taken and one of an address that is not here", func([]types.MovePort) {}, "port 3000/tcp is published by|publishes on 192.168.77.7", 2},
		{"both off", func(l []types.MovePort) { l[0].Off, l[1].Off = true, true }, "|", 0},
		{"free ones", func(l []types.MovePort) { l[0].To, l[1].ToAddress = "3999", "" }, "|", 0},
		{"a taken one the user frees", func(l []types.MovePort) { l[0].Wait, l[1].Off = true, true }, "port 3000/tcp is published by|", 0},
		{"the same one twice", func(l []types.MovePort) { l[0].To, l[1].ToAddress = "8091", "" }, "|port 8091/tcp is given to two", 1},
		{"one that is no port", func(l []types.MovePort) { l[0].To, l[1].Off = "99999", true }, "is not a port|", 1},
	} {
		t.Run("GIVEN "+tc.given+": WHEN checked -> THEN each port says what is in its way", func(t *testing.T) {
			d := DemoDeps(t.TempDir(), false)
			d.Host.Addresses = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("192.168.1.10")} }
			s := New(d)
			p := types.MovePlan{Name: "notes", Compose: compose}
			first, err := s.MoveCheck(t.Context(), p)
			if err != nil || len(first.Ports) != 2 {
				t.Fatal(err, first.Ports)
			}
			p.Ports = first.Ports
			tc.edit(p.Ports)
			c, err := s.MoveCheck(t.Context(), p)
			if err != nil || c.Error != "" {
				t.Fatal(err, c.Error)
			}
			for i, want := range strings.Split(tc.want, "|") {
				if got := c.Ports[i].Problem; want == "" && got != "" || !strings.Contains(got, want) {
					t.Errorf("port %d: %q, want %q", i, got, want)
				}
			}
			stops := 0
			for _, n := range c.Notes {
				if n.Stop {
					stops++
				}
			}
			if stops != tc.stops {
				t.Errorf("%d stops: %+v", stops, c.Notes)
			}
		})
	}
}

// TestClean deletes only what is the stack's own.
func TestClean(t *testing.T) {
	d := DemoDeps(t.TempDir(), false)
	var ran []string
	run := d.Exec
	d.Exec = func(ctx context.Context, argv []string) (string, string, error) {
		if argv[0] == "rm" {
			ran = append(ran, argv[len(argv)-1])
		}
		return run(ctx, argv)
	}
	s := New(d)
	const used = "/srv/stacks/media/jellyfin"
	for _, tc := range []struct{ given, path, want string }{
		{"a folder of its own", "/mnt/pool/backup", ""},
		{"a folder that is gone", "/mnt/pool/nothing", ""},
		{"a folder something else uses", used, "uses it"},
		{"a folder above one something else uses", filepath.Dir(used), "uses it"},
		{"a whole disk", "/mnt/pool", "main folder"},
		{"a system folder", "/etc/app", "main folder"},
		{"a way up", "/mnt/pool/../../etc", "full path"},
		{"Cortex's own folder", d.Dir, "main folder"},
	} {
		t.Run("GIVEN "+tc.given+": WHEN deleted -> THEN only its own goes", func(t *testing.T) {
			ran = nil
			err := s.clean(t.Context(), tc.path)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("got %v", err)
			}
			if deleted := len(ran) > 0; deleted != (tc.given == "a folder of its own") {
				t.Errorf("ran %v", ran)
			}
		})
	}
}

// TestReceiveFolder makes a folder that is not there yet when only its path
// changes. A copy makes its own, and one that is there is left alone.
func TestReceiveFolder(t *testing.T) {
	const compose = "services:\n  app:\n    image: notes/app:1\n    volumes: [\"/mnt/pool/notes:/data\"]\n"
	for _, tc := range []struct {
		given, how, path string
		made             []string
	}{
		{"a new path", howPath, "/srv/new/notes", []string{"/srv/new/notes"}},
		{"a path that is there", howPath, "/mnt/pool/backup", nil},
		{"a copy", howCopy, "/srv/new/notes", nil},
	} {
		t.Run("GIVEN "+tc.given+": WHEN the stack arrives -> THEN only a missing folder that is not copied is made", func(t *testing.T) {
			d := DemoDeps(t.TempDir(), false)
			d.CanCopy = func() bool { return true }
			var made []string
			run := d.Exec
			d.Exec = func(ctx context.Context, argv []string) (string, string, error) {
				if argv[0] == "mkdir" {
					made = append(made, argv[len(argv)-1])
				}
				return run(ctx, argv)
			}
			err := New(d).Receive(t.Context(), types.MoveBegin{ID: "0123456789abcdef", Plan: types.MovePlan{
				Name: "notes", Compose: compose, Choices: []types.MoveChoice{{Source: "/mnt/pool/notes", How: tc.how, Path: tc.path}},
			}}, "t")
			if err != nil || !slices.Equal(made, tc.made) {
				t.Errorf("made %v, want %v (%v)", made, tc.made, err)
			}
		})
	}
}

// TestLook reads a stack that Cortex did not make.
func TestLook(t *testing.T) {
	s := New(DemoDeps(t.TempDir(), false))
	v, err := s.Look(t.Context(), types.MoveWhat{Stack: "media"})
	if err != nil {
		t.Fatal(err)
	}
	if v.Name != "media" || len(v.Containers) == 0 || len(v.Mounts) == 0 || len(v.Images) == 0 || len(v.Ports) == 0 {
		t.Fatalf("%+v", v)
	}
	for _, i := range v.Images {
		if !strings.HasPrefix(i.Digest, "sha256:") {
			t.Errorf("%s has no version", i.Ref)
		}
	}
	for _, m := range v.Mounts {
		if m.System != systemPath(m.Source) {
			t.Errorf("%+v", m)
		}
	}
	if _, err := s.Look(t.Context(), types.MoveWhat{Stack: "nothing"}); err == nil {
		t.Error("a stack that is not there can move")
	}
}

// TestLookLeft stops a move that would leave a running service behind: the
// file that is kept has less in it than what runs.
func TestLookLeft(t *testing.T) {
	s := demoService(t)
	if err := s.save("media", "20261215-100000-000", types.StackFiles{Compose: "services:\n  jellyfin:\n    image: jellyfin/jellyfin:10.11.4\n"}); err != nil {
		t.Fatal(err)
	}
	v, err := s.Look(t.Context(), types.MoveWhat{Stack: "media"})
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, n := range v.Notes {
		if n.Stop && strings.Contains(n.Text, "does not have it") {
			left = append(left, n.Service)
		}
	}
	if want := []string{"gluetun", "media-migrate", "qbittorrent"}; !slices.Equal(left, want) {
		t.Errorf("left behind: %v, want %v", left, want)
	}
}

// TestPointers finds who uses the old address, whole words only.
func TestPointers(t *testing.T) {
	s := demoService(t)
	if _, err := s.Deploy(t.Context(), types.StackDraft{Name: "page", Compose: "services:\n  a:\n    image: p/a:1\n    environment:\n      API: http://192.168.1.10:8096/x\n      NEAR: http://192.168.1.10:80961\n      OTHER: http://192.168.1.100:8096\n"}, ""); err != nil {
		t.Fatal(err)
	}
	finish(t, s, "page")
	v, err := s.Pointers(t.Context(), types.MoveLookup{Hosts: []string{"192.168.1.10"}, Ports: []int{8096}})
	if err != nil || len(v.Pointers) != 1 || v.Pointers[0].Where != "API" {
		t.Errorf("%v %+v", err, v)
	}
}

func TestServerArgs(t *testing.T) {
	ok := strings.Fields("rsync --server -vlogDtpAXHrSe.LsfxCIvu --delete --partial --numeric-ids . /")
	if got, err := serverArgs(ok, "/data/"); err != nil || got[len(got)-1] != "/data/" {
		t.Errorf("%v %v", got, err)
	}
	for _, bad := range []string{
		"rsync --server --sender -a . /", "rsync --server -a --rsync-path=x . /", "rsync --server -a --log-file=/etc/x . /",
		"sh --server -a . /", "rsync --server -a /etc /", "rsync -a . /", "rsync --server --daemon . /", "rsync --server --temp-dir=/etc . /",
	} {
		if _, err := serverArgs(strings.Fields(bad), "/data/"); err == nil {
			t.Errorf("%s may run", bad)
		}
	}
}

// TestSource stops, keeps and gives back the policy of each container.
func TestSource(t *testing.T) {
	s := demoService(t)
	ctx := context.Background()
	const id = "0123456789abcdef"
	before := map[string]string{}
	for _, c := range s.Data(ctx).Containers {
		if c.Stack == "media" {
			before[c.Name] = c.State
		}
	}
	stop := types.MoveStop{ID: id, What: types.MoveWhat{Stack: "media"}, To: "two", Confirm: true}
	for range 2 { // the second is the answer that got lost
		if err := s.Leave(ctx, stop, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range s.Data(ctx).Containers {
		if c.Stack != "media" {
			continue
		}
		if c.State == "running" || c.MovedTo != "two" || c.Attention != "" {
			t.Errorf("%s %s %q %q", c.Name, c.State, c.MovedTo, c.Attention)
		}
		r, _, err := s.record(ctx, c.ID)
		if err != nil || r.HostConfig.RestartPolicy.Name != "no" {
			t.Errorf("%s restarts: %q %v", c.Name, r.HostConfig.RestartPolicy.Name, err)
		}
	}
	for range 2 {
		if err := s.Return(ctx, id, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range s.Data(ctx).Containers {
		if was, ok := before[c.Name]; ok && was == "running" && (c.State != was || c.MovedTo != "") {
			t.Errorf("%s was %s and is %s", c.Name, was, c.State)
		}
	}
}

// TestRealPorts has the real Compose read a file before and after its ports
// were chosen. It only reads: nothing is started.
func TestRealPorts(t *testing.T) {
	s, _ := realDocker(t)
	const compose = `services:
  dns:
    image: alpine:3
    ports:
      - 1000:3000
      - "192.168.1.100:53:53"
      - "192.168.1.100:53:53/udp"
      - "${WEB}:80" # the page
      - 8000-8002:9000-9002
      - 7
    volumes:
      - data:/data
volumes:
  data:
`
	d := types.StackDraft{Name: "cortex-test-ports", Compose: compose, Env: "WEB=1080\n"}
	dr, err := s.read(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	want := dr.m.ports()
	for i := range want {
		switch want[i].Published {
		case "53":
			want[i].Off, want[i].ToAddress, want[i].To = want[i].Proto == "tcp", "10.0.0.2", "5353"
		case "8001":
			want[i].Off = true
		}
	}
	if d.Compose, err = withPorts(compose, dr.m, want); err != nil {
		t.Fatal(err)
	}
	if dr, err = s.read(t.Context(), d); err != nil {
		t.Fatalf("%v\n%s", err, d.Compose)
	}
	var got []string
	for _, p := range dr.m.Services["dns"].Ports {
		got = append(got, strings.TrimPrefix(p.IP+":"+p.Published+":"+fmt.Sprint(p.Target)+"/"+p.Proto, ":"))
	}
	if all := strings.Join(got, " "); all != "1000:3000/tcp 10.0.0.2:5353:53/udp 1080:80/tcp 8000:9000/tcp 8002:9002/tcp :7/tcp" {
		t.Errorf("got %s\n%s", all, d.Compose)
	}
}

// TestRealTied moves a container away from one that uses its network, with
// the real Docker: that one stops, comes back with a network, and stays.
func TestRealTied(t *testing.T) {
	s, run := realDocker(t)
	const stack, id = "cortex-test-tied", "0123456789abcdef"
	const compose = "services:\n  vpn:\n    image: alpine:3\n    container_name: cortex-test-tied-vpn\n    init: true\n    restart: unless-stopped\n    command: sleep 600\n" +
		"  dl:\n    image: alpine:3\n    container_name: cortex-test-tied-dl\n    init: true\n    restart: unless-stopped\n    network_mode: service:vpn\n    depends_on: [vpn]\n    command: sleep 600\n"
	t.Cleanup(func() {
		_ = exec.Command("docker", "-H", "unix://"+os.Getenv("DOCKER_TEST_SOCKET"), "rm", "-f", stack+"-dl", stack+"-vpn").Run()
		_ = exec.Command("docker", "-H", "unix://"+os.Getenv("DOCKER_TEST_SOCKET"), "network", "rm", stack+"_default").Run()
	})
	s.d.Runner = &detach.Runner{Dir: filepath.Join(s.d.Dir, "runs"), Poll: 50 * time.Millisecond}
	if _, err := s.Deploy(t.Context(), types.StackDraft{Name: stack, Compose: compose}, ""); err != nil {
		t.Fatal(err)
	}
	finish(t, s, stack)
	w := types.MoveWhat{Stack: stack, Services: []string{"vpn"}}
	for _, one := range []string{"vpn", "dl"} {
		if v, err := s.Look(t.Context(), types.MoveWhat{Stack: stack, Services: []string{one}}); err != nil || v.Compose == "" {
			t.Fatalf("%s: %v %+v", one, err, v)
		}
	}
	stop := types.MoveStop{ID: id, What: w, To: "two"}
	if err := s.Leave(t.Context(), stop, ""); err != nil {
		t.Fatal(err)
	}
	if v := run("inspect", "-f", "{{.State.Running}} {{.HostConfig.RestartPolicy.Name}}", stack+"-dl"); v != "false no" {
		t.Errorf("left: %s", v)
	}
	if err := s.Return(t.Context(), id, ""); err != nil {
		t.Fatal(err)
	}
	if v := run("exec", stack+"-dl", "ip", "-o", "-4", "addr"); !strings.Contains(v, "eth0") {
		t.Errorf("back without a network: %s", v)
	}
	if err := s.Leave(t.Context(), stop, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Forget(t.Context(), id, ""); err != nil {
		t.Fatal(err)
	}
	if v := run("ps", "-a", "--filter", "name="+stack, "--format", "{{.Names}} {{.State}}"); v != stack+"-dl exited" {
		t.Errorf("gone: %s", v)
	}
	if f, err := s.Files(stack); err != nil || f.Compose != compose {
		t.Errorf("its file: %v\n%s", err, f.Compose)
	}
}
