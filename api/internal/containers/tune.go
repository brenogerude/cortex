// internal/containers/tune.go - who can reach a stack's ports and how much
// memory and CPU its services may use, changed in the text of its Compose
// file. Only the words that change are touched: comments and order stay.
package containers

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"

	"cortex/api/internal/types"
)

var (
	memoryRe = regexp.MustCompile(`(?i)^[1-9]\d*(\.\d+)?[kmg]b?$`)
	cpusRe   = regexp.MustCompile(`^\d+(\.\d+)?$`)
)

// where a limit may be written: the short way Cortex writes it, or Compose's
// own section for it.
var limitPaths = map[string][][]string{
	"mem_limit": {{"mem_limit"}, {"deploy", "resources", "limits", "memory"}},
	"cpus":      {{"cpus"}, {"deploy", "resources", "limits", "cpus"}},
}

// Tune reads the ports and limits of a Compose file, after changing them to
// what t.Services says.
func (s *Service) Tune(t types.StackTuning) (types.StackTuning, error) {
	out := types.StackTuning{Compose: t.Compose, Services: []types.ServiceTuning{}, Addresses: []types.ServerAddress{}}
	if s.d.Host.Links != nil {
		out.Addresses = append(out.Addresses, s.d.Host.Links()...)
	}
	for _, sv := range t.Services {
		var err error
		if out.Compose, err = tuneService(out.Compose, sv); err != nil {
			return out, err
		}
	}
	root, err := composeRoot(out.Compose)
	if err != nil {
		return out, err
	}
	for n, sv := range fields(child(root, "services")) {
		v := types.ServiceTuning{Name: n, Memory: scalar(limitNode(sv, "mem_limit")), CPUs: scalar(limitNode(sv, "cpus")), Ports: []types.PortTuning{}}
		for i, p := range items(child(sv, "ports")) {
			if pt, ok := readPort(p); ok {
				pt.Index = i
				v.Ports = append(v.Ports, pt)
			}
		}
		out.Services = append(out.Services, v)
	}
	return out, nil
}

func composeRoot(text string) (ast.Node, error) {
	f, err := parser.ParseBytes([]byte(text), 0)
	if err != nil || len(f.Docs) == 0 || f.Docs[0].Body == nil {
		return nil, errors.New("the Compose file cannot be read: fix it first")
	}
	return f.Docs[0].Body, nil
}

func serviceNode(text, service string) (ast.Node, error) {
	root, err := composeRoot(text)
	if err != nil {
		return nil, err
	}
	n := child(child(root, "services"), service)
	if n == nil {
		return nil, fmt.Errorf("no service %s in this file", service)
	}
	return n, nil
}

func limitNode(sv ast.Node, key string) ast.Node {
	for _, path := range limitPaths[key] {
		n := sv
		for _, k := range path {
			n = child(n, k)
		}
		if n != nil {
			return n
		}
	}
	return nil
}

func scalar(n ast.Node) string {
	if v, ok := n.(*ast.StringNode); ok {
		return v.Value
	}
	if _, ok := n.(ast.ScalarNode); ok {
		return n.GetToken().Value
	}
	return ""
}

func tuneService(text string, want types.ServiceTuning) (string, error) {
	if want.Memory != "" && !memoryRe.MatchString(want.Memory) {
		return text, errors.New("memory is written like 512m or 2g")
	}
	if n, _ := strconv.ParseFloat(want.CPUs, 64); want.CPUs != "" && (!cpusRe.MatchString(want.CPUs) || n <= 0) {
		return text, errors.New("CPUs are a number like 0.5 or 2")
	}
	for _, l := range []struct{ key, value string }{{"mem_limit", want.Memory}, {"cpus", want.CPUs}} {
		sv, err := serviceNode(text, want.Name)
		if err != nil {
			return text, err
		}
		if text, err = setField(text, sv, limitNode(sv, l.key), l.key, l.value); err != nil {
			return text, err
		}
	}
	for _, p := range want.Ports {
		addr, err := netip.ParseAddr(p.Address)
		if p.Address != "" && err != nil {
			return text, fmt.Errorf("%s is not an address", p.Address)
		}
		sv, err := serviceNode(text, want.Name)
		if err != nil {
			return text, err
		}
		list := items(child(sv, "ports"))
		if p.Index < 0 || p.Index >= len(list) {
			return text, errors.New("the ports changed meanwhile: open this again")
		}
		n := list[p.Index]
		was, ok := readPort(n)
		if !ok || was.Address == p.Address {
			continue
		}
		if long := child(n, "target"); long != nil {
			text, err = setField(text, n, child(n, "host_ip"), "host_ip", p.Address)
		} else {
			to := was.Published + ":" + was.Container
			if p.Address != "" {
				to = net.JoinHostPort(addr.String(), to)
			}
			if was.Proto != "tcp" {
				to += "/" + was.Proto
			}
			text, err = replaceAt(text, n, `"`+to+`"`)
		}
		if err != nil {
			return text, err
		}
	}
	return text, nil
}

// readPort reads one entry of ports; false: it publishes nothing Cortex can
// place (a random port, or one written with a variable in its address).
func readPort(n ast.Node) (types.PortTuning, bool) {
	if target := child(n, "target"); target != nil {
		v := types.PortTuning{Container: scalar(target), Published: scalar(child(n, "published")), Address: scalar(child(n, "host_ip")), Proto: scalar(child(n, "protocol"))}
		if v.Proto == "" {
			v.Proto = "tcp"
		}
		v.Address = everywhere(v.Address)
		return v, v.Published != ""
	}
	text, proto, _ := strings.Cut(scalar(n), "/")
	if proto == "" {
		proto = "tcp"
	}
	// The container's port has no colon of its own; what is before may
	// (${PORT:-80}, [::1]), and then only a plain address is understood.
	i := strings.LastIndex(text, ":")
	if i < 0 {
		return types.PortTuning{}, false
	}
	v := types.PortTuning{Container: text[i+1:], Published: text[:i], Proto: proto}
	j := strings.LastIndex(v.Published, ":")
	if k := strings.Index(v.Published, "$"); k >= 0 {
		j = strings.LastIndex(v.Published[:k], ":")
	}
	if j >= 0 {
		v.Address, v.Published = strings.Trim(v.Published[:j], "[]"), v.Published[j+1:]
		if _, err := netip.ParseAddr(v.Address); err != nil {
			return v, false
		}
	}
	v.Address = everywhere(v.Address)
	return v, v.Published != "" && !strings.ContainsAny(v.Container, "}$")
}

func everywhere(addr string) string {
	if a, err := netip.ParseAddr(addr); err == nil && a.IsUnspecified() {
		return ""
	}
	return addr
}

var errOneLine = errors.New("this part of the file is written on one line: change it there")

// setField sets, adds or removes key of a block mapping. at is its value
// now, nil when it has none.
func setField(text string, parent, at ast.Node, key, value string) (string, error) {
	if at != nil && value != "" {
		return replaceAt(text, at, value)
	}
	if at == nil && value == "" {
		return text, nil
	}
	lines := strings.Split(text, "\n")
	if at != nil {
		pos := at.GetToken().Position
		before := lines[pos.Line-1][:pos.Column-1]
		f := strings.Fields(before)
		if len(f) != 1 || !strings.HasSuffix(f[0], ":") {
			return text, errOneLine
		}
		return strings.Join(slices.Delete(lines, pos.Line-1, pos.Line), "\n"), nil
	}
	m, ok := parent.(*ast.MappingNode)
	if ok && m.IsFlowStyle {
		return text, errOneLine
	}
	for k, v := range fields(parent) {
		// After the image, where a reader looks; else after the first
		// field that is one line.
		if k != "image" && k != "target" && k != "published" {
			continue
		}
		pos := v.GetToken().Position
		line := lines[pos.Line-1]
		col := strings.Index(line, k)
		return strings.Join(slices.Insert(lines, pos.Line, strings.Repeat(" ", col)+key+": "+value), "\n"), nil
	}
	return text, errOneLine
}

// replaceAt writes to where the scalar n is, quotes included.
func replaceAt(text string, n ast.Node, to string) (string, error) {
	lines := strings.Split(text, "\n")
	pos := n.GetToken().Position
	if pos.Line > len(lines) || pos.Column-1 > len(lines[pos.Line-1]) {
		return text, errOneLine
	}
	line := lines[pos.Line-1]
	old := scalar(n)
	i := strings.Index(line[pos.Column-1:], old)
	if i < 0 {
		return text, errOneLine
	}
	i += pos.Column - 1
	j := i + len(old)
	if i > 0 && j < len(line) && line[i-1] == line[j] && strings.ContainsRune(`"'`, rune(line[j])) {
		i, j = i-1, j+1
	}
	lines[pos.Line-1] = line[:i] + to + line[j:]
	return strings.Join(lines, "\n"), nil
}
