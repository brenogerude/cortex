package cluster

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
	"cortex/api/pkg/shared/pki"
	"cortex/api/pkg/shared/rpc"
)

const base = "http://192.168.1.157:8080"

func TestCreateJoin(t *testing.T) {
	cases := []struct {
		given, when, then string
		req               types.JoinRequest
		base              string
		wantErr           string
		wantAgents        []string
		agents            []Agent // already linked before the join
		pending           string  // node with a waiting join command
	}{
		{"a machine", "only its name is given", "its core agent; modules come with the claim",
			types.JoinRequest{Name: "nas"}, base, "", []string{"nas"}, nil, ""},
		{"a name", "it has capitals", "refused", types.JoinRequest{Name: "MyNAS"}, base, "lowercase", nil, nil, ""},
		{"a name", "it leaves no room for a module suffix", "refused",
			types.JoinRequest{Name: strings.Repeat("a", 30)}, base, "32 characters", nil, nil, ""},
		{"a port", "it is privileged", "refused", types.JoinRequest{Name: "n", Port: 22}, base, "port", nil, nil, ""},
		{"a port", "the storage daemon's port would pass 65535", "refused", types.JoinRequest{Name: "n", Port: 65534}, base, "port", nil, nil, ""},
		{"the master address", "it carries shell characters", "refused",
			types.JoinRequest{Name: "n"}, "http://x;rm -rf /", "master's address", nil, nil, ""},
		{"a name", "it is the master's own", "refused",
			types.JoinRequest{Name: rpc.MasterName}, base, "1-32 lowercase", nil, nil, ""},
		{"a name", "it is the local daemon's", "refused",
			types.JoinRequest{Name: rpc.LocalNode}, base, "1-32 lowercase", nil, nil, ""},
		{"a name", "an agent already holds it", "refused",
			types.JoinRequest{Name: "opi5"}, base, "already linked", nil,
			[]Agent{{Name: "opi5", Host: "10.42.0.2", Port: 9450, Joined: true, Node: "opi5"}}, ""},
		{"a name", "it is a joined node's module daemon", "refused",
			types.JoinRequest{Name: "opi5-network"}, base, "clash with node opi5", nil,
			[]Agent{{Name: "opi5", Host: "10.42.0.2", Port: 9450, Joined: true, Node: "opi5"}}, ""},
		{"a name", "a joined node would own it as its module daemon", "refused",
			types.JoinRequest{Name: "opi5-storage"}, base, "clash with node opi5", nil,
			[]Agent{{Name: "opi5", Host: "10.42.0.2", Port: 9450, Joined: true, Node: "opi5"}}, ""},
		{"a name", "a joined node is its module daemon's prefix", "refused",
			types.JoinRequest{Name: "opi5"}, base, "named opi5-network is already linked", nil,
			[]Agent{{Name: "opi5-network", Host: "10.42.0.2", Port: 9450, Joined: true, Node: "opi5-network"}}, ""},
		{"a name", "a waiting join already holds it", "refused",
			types.JoinRequest{Name: "opi5"}, base, "already waiting", nil, nil, "opi5"},
		{"a name", "a waiting join would own it as its module daemon", "refused",
			types.JoinRequest{Name: "opi5-network"}, base, "waiting join of opi5", nil, nil, "opi5"},
		{"a fresh name", "other nodes are linked and waiting", "its core agent",
			types.JoinRequest{Name: "opi6"}, base, "", []string{"opi6"},
			[]Agent{{Name: "opi5", Host: "10.42.0.2", Port: 9450, Joined: true, Node: "opi5"}}, "opi7"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			s, _, _ := newMaster(t, "storage")
			s.st.Agents = append(s.st.Agents, c.agents...)
			if c.pending != "" {
				if _, err := s.CreateJoin(types.JoinRequest{Name: c.pending}, base, ""); err != nil {
					t.Fatal(err)
				}
			}
			got, err := s.CreateJoin(c.req, c.base, "")
			if c.wantErr != "" {
				if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(got.Agents, ",") != strings.Join(c.wantAgents, ",") {
				t.Fatalf("agents = %v, want %v", got.Agents, c.wantAgents)
			}
			if !strings.HasPrefix(got.Command, "curl -fsSL "+base+"/api/join/") || !strings.HasSuffix(got.Command, "/install.sh | sudo sh") {
				t.Fatalf("command = %q", got.Command)
			}
		})
	}
}

func tokenOf(t *testing.T, cmd string) string {
	t.Helper()
	for _, f := range strings.Fields(cmd) {
		if i := strings.Index(f, "/api/join/"); i >= 0 {
			return strings.TrimSuffix(f[i+len("/api/join/"):], "/install.sh")
		}
	}
	t.Fatalf("no token in %q", cmd)
	return ""
}

// The join command and its script download over a channel the new node can
// verify: pinned to a self-made certificate's key, plain https behind a
// proxy with a public certificate, and flagged insecure over http.
func TestCreateJoinCommand(t *testing.T) {
	const pin = "47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU="
	cases := []struct {
		given, when, then string
		base, pin         string
		wantCmd           string // prefix
		wantInsecure      bool
		wantScript        []string
		wantErr           string
	}{
		{"a master with a self-made certificate", "a join command is created over https", "every download is pinned to its key",
			"https://10.0.0.1:8443", pin, "curl -fsSLk --pinnedpubkey 'sha256//" + pin + "' https://10.0.0.1:8443/api/join/", false,
			[]string{`curl -fsSLk --pinnedpubkey 'sha256//` + pin + `' "$MASTER/api/join/$TOKEN/bin/cortex-core/$ARCH"`,
				`curl -fsSLk --pinnedpubkey 'sha256//` + pin + `' "$MASTER/api/join/$TOKEN/sums"`, "PIN='" + pin + "'"}, ""},
		{"a master behind a proxy with a public certificate", "a join command is created over https", "plain curl, normal certificate checks",
			"https://cortex.example.com", "", "curl -fsSL https://cortex.example.com/api/join/", false,
			[]string{`curl -fsSL "$MASTER/api/join/$TOKEN/bin/cortex-core/$ARCH"`, "PIN=''"}, ""},
		{"a master on plain http", "a join command is created", "the reply says it is insecure, no pin",
			base, pin, "curl -fsSL " + base + "/api/join/", true, []string{"PIN=''"}, ""},
		{"a pin", "it carries shell characters", "refused", "https://10.0.0.1:8443", "x'; rm -rf /", "", false, nil, "certificate pin"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			s, _, _ := newMaster(t, "storage")
			tk, err := s.CreateJoin(types.JoinRequest{Name: "nas"}, c.base, c.pin)
			if c.wantErr != "" {
				if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(tk.Command, c.wantCmd) || !strings.HasSuffix(tk.Command, "/install.sh | sudo sh") || tk.Insecure != c.wantInsecure {
				t.Fatalf("command = %q insecure = %v, want prefix %q insecure %v", tk.Command, tk.Insecure, c.wantCmd, c.wantInsecure)
			}
			if c.pin == "" || c.base != "https://10.0.0.1:8443" {
				if strings.Contains(tk.Command, "pinnedpubkey") {
					t.Fatalf("command = %q, want no pin", tk.Command)
				}
			}
			sh, err := s.JoinScript(tokenOf(t, tk.Command), c.base)
			if err != nil {
				t.Fatal(err)
			}
			ca, err := caFingerprint(s.ca.CertPEM)
			if err != nil || len(ca) != 64 {
				t.Fatalf("ca fingerprint %q: %v", ca, err)
			}
			want := append([]string{"CA_SHA256='" + ca + "'", `-pin "$PIN" -ca-sha256 "$CA_SHA256"`, "sha256sum -c"}, c.wantScript...)
			for _, w := range want {
				if !strings.Contains(sh, w) {
					t.Fatalf("script lacks %q:\n%s", w, sh)
				}
			}
		})
	}
}

func csrs(t *testing.T, caps ...string) types.JoinClaim {
	t.Helper()
	c := types.JoinClaim{CSRs: map[string]string{}}
	for _, cp := range caps {
		csr, _, err := pki.NewCSR(cp)
		if err != nil {
			t.Fatal(err)
		}
		c.CSRs[cp] = string(csr)
	}
	return c
}

// joined is one claimed part as the master records it.
type joined struct {
	name, addr, caps string
	baseline         bool
}

func TestJoinFlow(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		given, when, then string
		claim             func(t *testing.T, s *Service, token string) (types.JoinBundle, error)
		wantErr           error
		want              []joined
	}{
		{given: "a node that detected network and storage", when: "it claims", then: "its core owns the baseline, one daemon per module",
			claim: func(t *testing.T, s *Service, token string) (types.JoinBundle, error) {
				return s.ClaimJoin(ctx, token, "10.0.0.5", csrs(t, "storage", "core", "network"))
			},
			want: []joined{{"nas", "10.0.0.5:9500", "", true}, {"nas-network", "10.0.0.5:9501", "network", false}, {"nas-storage", "10.0.0.5:9502", "storage", false}}},
		{given: "a node that detected no module", when: "it claims", then: "its core only",
			claim: func(t *testing.T, s *Service, token string) (types.JoinBundle, error) {
				return s.ClaimJoin(ctx, token, "10.0.0.5", csrs(t, "core"))
			},
			want: []joined{{"nas", "10.0.0.5:9500", "", true}}},
		{given: "a node that detected storage only", when: "it claims", then: "storage keeps its fixed port",
			claim: func(t *testing.T, s *Service, token string) (types.JoinBundle, error) {
				return s.ClaimJoin(ctx, token, "10.0.0.5", csrs(t, "core", "storage"))
			},
			want: []joined{{"nas", "10.0.0.5:9500", "", true}, {"nas-storage", "10.0.0.5:9502", "storage", false}}},
		{given: "a node that detected Docker only", when: "it claims", then: "containers takes its fixed port",
			claim: func(t *testing.T, s *Service, token string) (types.JoinBundle, error) {
				return s.ClaimJoin(ctx, token, "10.0.0.5", csrs(t, "core", "containers"))
			},
			want: []joined{{"nas", "10.0.0.5:9500", "", true}, {"nas-containers", "10.0.0.5:9503", "containers", false}}},
		{given: "a used command", when: "it is claimed again", then: "gone", wantErr: ErrJoinGone,
			claim: func(t *testing.T, s *Service, token string) (types.JoinBundle, error) {
				if _, err := s.ClaimJoin(ctx, token, "10.0.0.5", csrs(t, "core")); err != nil {
					t.Fatal(err)
				}
				return s.ClaimJoin(ctx, token, "10.0.0.6", csrs(t, "core"))
			}},
		{given: "an expired command", when: "it is claimed", then: "gone", wantErr: ErrJoinGone,
			claim: func(t *testing.T, s *Service, token string) (types.JoinBundle, error) {
				now = now.Add(JoinTTL)
				return s.ClaimJoin(ctx, token, "10.0.0.5", csrs(t, "core"))
			}},
		{given: "a claim", when: "it has no core request", then: "refused", wantErr: ErrInvalid,
			claim: func(t *testing.T, s *Service, token string) (types.JoinBundle, error) {
				return s.ClaimJoin(ctx, token, "10.0.0.5", csrs(t, "network"))
			}},
		{given: "a claim", when: "it names an unknown module", then: "refused", wantErr: ErrInvalid,
			claim: func(t *testing.T, s *Service, token string) (types.JoinBundle, error) {
				return s.ClaimJoin(ctx, token, "10.0.0.5", csrs(t, "core", "gpu"))
			}},
		{given: "a fresh command", when: "a program outside Cortex's is asked for", then: "refused", wantErr: ErrInvalid,
			claim: func(t *testing.T, s *Service, token string) (types.JoinBundle, error) {
				_, err := s.JoinBinary(token, "cortex-evil", "amd64")
				return types.JoinBundle{}, err
			}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			now = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
			s, _, _ := newMaster(t, "storage")
			s.d.Now = func() time.Time { return now }
			tk, err := s.CreateJoin(types.JoinRequest{Name: "nas", Port: 9500}, base, "")
			if err != nil {
				t.Fatal(err)
			}
			token := tokenOf(t, tk.Command)
			sh, err := s.JoinScript(token, base)
			if err != nil || !strings.Contains(sh, `/bin/cortex-core/$ARCH"`) ||
				!strings.Contains(sh, `exec "$DIR/cortex-core" join -master "$MASTER" -token "$TOKEN" -dir "$DIR" -pin "$PIN" -ca-sha256 "$CA_SHA256"`) || !strings.Contains(sh, "TOKEN='"+token+"'") {
				t.Fatalf("script: %v\n%s", err, sh)
			}
			b, err := c.claim(t, s, token)
			if c.wantErr != nil {
				if !errors.Is(err, c.wantErr) {
					t.Fatalf("err = %v, want %v", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got []joined
			for _, a := range s.List().Agents {
				got = append(got, joined{a.Name, a.Address, strings.Join(a.Capabilities, ","), false})
			}
			for i, d := range b.Daemons {
				if i < len(got) {
					got[i].baseline = d.Baseline
				}
			}
			if len(got) != len(c.want) {
				t.Fatalf("agents = %+v, want %+v", got, c.want)
			}
			for i := range c.want {
				if got[i] != c.want[i] {
					t.Fatalf("agent %d = %+v, want %+v", i, got[i], c.want[i])
				}
			}
		})
	}
}

func TestJoinScriptParses(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	cases := []struct{ given, base, pin string }{
		{"a join over http", base, ""},
		{"a join pinned to a self-made certificate", "https://10.0.0.1:8443", "47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU="},
	}
	for _, c := range cases {
		script := renderScript(c.base, "tok_EN-123", "nas", c.pin, strings.Repeat("ab", 32))
		cmd := exec.Command(sh, "-n")
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("GIVEN %s: WHEN sh -n reads the script -> THEN it parses; got %v: %s\n%s", c.given, err, out, script)
		}
	}
}

func TestUnlinkNode(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		given, when, then string
		unlink            string
		wantErr           error
		wantLeft          []string
	}{
		{given: "a joined node with a core and a storage daemon", when: "the node is unlinked", then: "both go, one call",
			unlink: "nas", wantLeft: nil},
		{given: "a joined node", when: "an unknown node is unlinked", then: "not found, nothing goes",
			unlink: "ghost", wantErr: ErrNotFound, wantLeft: []string{"nas", "nas-storage"}},
		{given: "a joined node", when: "its module daemon's name is unlinked as a node", then: "not found: a node is unlinked whole",
			unlink: "nas-storage", wantErr: ErrNotFound, wantLeft: []string{"nas", "nas-storage"}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			s, _, _ := newMaster(t, "storage")
			tk, err := s.CreateJoin(types.JoinRequest{Name: "nas", Port: 9500}, base, "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.ClaimJoin(ctx, tokenOf(t, tk.Command), "10.0.0.5", csrs(t, "core", "storage")); err != nil {
				t.Fatal(err)
			}
			var summary []types.NodeSummary
			for _, n := range s.Nodes().Nodes {
				if n.Node == "nas" {
					summary = append(summary, n)
				}
			}
			want := "sudo systemctl disable --now cortex-agent-nas cortex-agent-nas-storage && "
			if len(summary) != 2 || !strings.HasPrefix(summary[0].Uninstall, want) || summary[0].Uninstall != summary[1].Uninstall {
				t.Fatalf("summary = %+v, want both in node nas with one uninstall starting %q", summary, want)
			}
			_, err = s.UnlinkNode(ctx, c.unlink)
			if !errors.Is(err, c.wantErr) {
				t.Fatalf("err = %v, want %v", err, c.wantErr)
			}
			var left []string
			for _, a := range s.List().Agents {
				left = append(left, a.Name)
			}
			if strings.Join(left, ",") != strings.Join(c.wantLeft, ",") {
				t.Fatalf("left = %v, want %v", left, c.wantLeft)
			}
		})
	}
}
