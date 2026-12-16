package containers

import (
	"fmt"
	"strings"
	"testing"

	"cortex/api/internal/types"
)

func TestTune(t *testing.T) {
	s := demoService(t)
	const file = `# mine
services:
  app:
    image: nginx # the web
    ports:
      - 8080:80
      - "127.0.0.1:53:53/udp"
      - ${WEB:-81}:81
      - target: 90
        published: "9000"
      - 99
  db:
    image: redis
    mem_limit: "1g"
    deploy:
      resources:
        limits:
          cpus: '0.5'   # enough
`
	read := func(v types.StackTuning) string {
		var out []string
		for _, sv := range v.Services {
			out = append(out, fmt.Sprintf("%s mem=%s cpus=%s", sv.Name, sv.Memory, sv.CPUs))
			for _, p := range sv.Ports {
				out = append(out, fmt.Sprintf("%d:%s|%s|%s/%s", p.Index, p.Address, p.Published, p.Container, p.Proto))
			}
		}
		return strings.Join(out, " ")
	}
	v, err := s.Tune(types.StackTuning{Compose: file})
	if want := "app mem= cpus= 0:|8080|80/tcp 1:127.0.0.1|53|53/udp 2:|${WEB:-81}|81/tcp 3:|9000|90/tcp db mem=1g cpus=0.5"; err != nil || read(v) != want || v.Compose != file || len(v.Addresses) != 2 {
		t.Fatalf("read %v\n%s\nwant\n%s", err, read(v), want)
	}
	at := func(i int, addr string) types.ServiceTuning {
		return types.ServiceTuning{Name: "app", Ports: []types.PortTuning{{Index: i, Address: addr}}}
	}
	for _, c := range []struct {
		given     string
		set       types.ServiceTuning
		old, next string // the line that changes; "" old: next is new
	}{
		{"a port for this server only", at(0, "127.0.0.1"), "- 8080:80", `- "127.0.0.1:8080:80"`},
		{"a port for every network", at(1, ""), `- "127.0.0.1:53:53/udp"`, `- "53:53/udp"`},
		{"a port written with a variable", at(2, "10.8.0.1"), `- ${WEB:-81}:81`, `- "10.8.0.1:${WEB:-81}:81"`},
		{"an IPv6 address", at(0, "::1"), "- 8080:80", `- "[::1]:8080:80"`},
		{"a port in the long form", at(3, "10.8.0.1"), "      - target: 90\n", "      - target: 90\n        host_ip: 10.8.0.1\n"},
		{"a memory limit", types.ServiceTuning{Name: "app", Memory: "512m"}, "nginx # the web\n", "nginx # the web\n    mem_limit: 512m\n"},
		{"limits where they are", types.ServiceTuning{Name: "db", Memory: "2g", CPUs: "1.5"}, "mem_limit: \"1g\"\n    deploy:\n      resources:\n        limits:\n          cpus: '0.5'", "mem_limit: 2g\n    deploy:\n      resources:\n        limits:\n          cpus: 1.5"},
		{"no memory limit", types.ServiceTuning{Name: "db", CPUs: "0.5"}, "    mem_limit: \"1g\"\n", ""},
	} {
		t.Run("GIVEN "+c.given+": WHEN written -> THEN only its line changes", func(t *testing.T) {
			got, err := s.Tune(types.StackTuning{Compose: file, Services: []types.ServiceTuning{c.set}})
			want := strings.Replace(file, c.old, c.next, 1)
			got.Compose = strings.ReplaceAll(got.Compose, "cpus: 0.5 ", "cpus: '0.5' ")
			if err != nil || got.Compose != want {
				t.Fatalf("%v\n%s", err, got.Compose)
			}
			if c.set.Name == "app" && c.set.Memory == "" && !strings.Contains(read(got), fmt.Sprintf("%d:%s|", c.set.Ports[0].Index, c.set.Ports[0].Address)) {
				t.Fatalf("read back: %s", read(got))
			}
		})
	}
	for _, c := range []struct {
		given, compose string
		set            types.ServiceTuning
		want           string
	}{
		{"a wrong memory", file, types.ServiceTuning{Name: "app", Memory: "512"}, "like 512m"},
		{"a wrong CPU", file, types.ServiceTuning{Name: "app", CPUs: "0"}, "like 0.5"},
		{"a wrong address", file, at(0, "x\n  y: 1"), "not an address"},
		{"a service that is gone", file, types.ServiceTuning{Name: "x"}, "no service x"},
		{"a service on one line", "services: {app: {image: nginx}}", types.ServiceTuning{Name: "app", Memory: "1g"}, "on one line"},
		{"broken YAML", "services:\n  a: [", types.ServiceTuning{Name: "a"}, "cannot be read"},
	} {
		if _, err := s.Tune(types.StackTuning{Compose: c.compose, Services: []types.ServiceTuning{c.set}}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("GIVEN %s: WHEN written -> THEN %q, got %v", c.given, c.want, err)
		}
	}
}
