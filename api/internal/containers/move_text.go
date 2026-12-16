// internal/containers/move_text.go - the Compose text of a stack that moves:
// new folders and ports written in place of the old ones, and one service
// taken out of a stack. Only the lines that change are touched.
package containers

import (
	"cmp"
	"fmt"
	"maps"
	"net"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/goccy/go-yaml/ast"

	"cortex/api/internal/types"
)

// plainPath is a path that can stand in a Compose file as it is.
var plainPath = regexp.MustCompile(`^/[^"'#:$\\\x00-\x1f]*$`)

// edit is one word of a file to replace.
type edit struct {
	line, col int // from 0
	old, new  string
}

// replaceAll makes the edits, last first, so none moves another.
func replaceAll(text string, edits []edit) (string, error) {
	slices.SortFunc(edits, func(a, b edit) int {
		return cmp.Or(cmp.Compare(b.line, a.line), cmp.Compare(b.col, a.col), strings.Compare(a.new, b.new))
	})
	lines := strings.Split(text, "\n")
	for i, e := range edits {
		if i > 0 && e.line == edits[i-1].line && e.col == edits[i-1].col {
			if e.new != edits[i-1].new {
				return text, fmt.Errorf("line %d is used twice and would need two paths: write it by hand", e.line+1)
			}
			continue
		}
		if e.line >= len(lines) || e.col > len(lines[e.line]) || !strings.Contains(lines[e.line][e.col:], e.old) {
			return text, fmt.Errorf("line %d could not be changed: write the new path by hand", e.line+1)
		}
		lines[e.line] = lines[e.line][:e.col] + strings.Replace(lines[e.line][e.col:], e.old, e.new, 1)
	}
	return strings.Join(lines, "\n"), nil
}

// splitVolume cuts "source:target:mode" at its colons, not at those inside
// ${NAME:-default}.
func splitVolume(v string) []string {
	out, depth, from := []string{}, 0, 0
	for i := 0; i < len(v); i++ {
		switch {
		case v[i] == '$' && i+1 < len(v) && v[i+1] == '{':
			depth++
		case v[i] == '}' && depth > 0:
			depth--
		case v[i] == ':' && depth == 0:
			out, from = append(out, v[from:i]), i+1
		}
	}
	return append(out, v[from:])
}

// withPaths writes the new folder of each old one in to, as Compose read
// them in m, over what the text has there.
func withPaths(text string, m model, to map[string]string) (string, error) {
	if len(to) == 0 {
		return text, nil
	}
	root, err := composeRoot(text)
	if err != nil {
		return text, err
	}
	var edits []edit
	put := func(n ast.Node, old, path string) {
		if pos := n.GetToken().Position; pos != nil && path != "" {
			edits = append(edits, edit{pos.Line - 1, pos.Column - 1, old, path})
		}
	}
	for n, sv := range fields(child(root, "services")) {
		source := map[string]string{} // by path in the container
		for _, v := range m.Services[n].Volumes {
			if v.Type == "bind" {
				source[filepath.Clean(v.Target)] = filepath.Clean(v.Source)
			}
		}
		for _, v := range items(child(sv, "volumes")) {
			if src := child(v, "source"); src != nil {
				put(src, scalar(src), to[source[filepath.Clean(scalar(child(v, "target")))]])
				continue
			}
			if p := splitVolume(scalar(v)); len(p) > 1 {
				put(v, p[0], to[source[filepath.Clean(p[1])]])
			}
		}
	}
	for kind, list := range map[string]map[string]named{"configs": m.Configs, "secrets": m.Secrets} {
		for n, c := range fields(child(root, kind)) {
			if f := child(c, "file"); f != nil && list[n].File != "" {
				put(f, scalar(f), to[filepath.Clean(list[n].File)])
			}
		}
	}
	return replaceAll(text, edits)
}

// withPorts writes the ports of each service that has one changed in want:
// its whole list, for Compose may read one line as many ports.
func withPorts(text string, m model, want []types.MovePort) (string, error) {
	for _, n := range slices.Sorted(maps.Keys(m.Services)) {
		var lines []string
		changed := false
		for _, p := range m.Services[n].Ports {
			v := p.move(n)
			if i := slices.IndexFunc(want, func(o types.MovePort) bool { return samePort(o, v) }); i >= 0 && p.Published != "" {
				w := want[i]
				changed = changed || w.Off || w.To != v.To || w.ToAddress != v.ToAddress
				if w.Off {
					continue
				}
				v = w
			}
			l := fmt.Sprint(v.Target)
			if v.To != "" {
				l = v.To + ":" + l
			}
			if v.ToAddress != "" {
				l = net.JoinHostPort(v.ToAddress, l)
			}
			if v.Proto != "tcp" {
				l += "/" + v.Proto
			}
			lines = append(lines, `"`+l+`"`)
		}
		if !changed {
			continue
		}
		var err error
		if text, err = setList(text, n, "ports", lines); err != nil {
			return text, fmt.Errorf("the ports of %s: %w", n, err)
		}
	}
	return text, nil
}

// setList writes the whole list key of a service; an empty one goes.
func setList(text, service, key string, list []string) (string, error) {
	sv, err := serviceNode(text, service)
	if err != nil {
		return text, err
	}
	e := entry(sv, key)
	if e == nil {
		return text, errOneLine
	}
	at := e.Key.GetToken().Position
	if l, ok := e.Value.(*ast.SequenceNode); ok && l.IsFlowStyle && l.End != nil && l.End.Position.Line > at.Line {
		lines := strings.Split(text, "\n")
		text = strings.Join(slices.Delete(lines, at.Line, l.End.Position.Line), "\n")
	}
	text = cut(text, at.Line-1)
	if len(list) == 0 {
		return text, nil
	}
	in := strings.Repeat(" ", at.Column-1)
	add := []string{in + key + ":"}
	for _, l := range list {
		add = append(add, in+"  - "+l)
	}
	return strings.Join(slices.Insert(strings.Split(text, "\n"), at.Line-1, add...), "\n"), nil
}

// ---- some services of a stack --------------------------------------------

// entries is the keys of a block mapping, in order.
func entries(mapping ast.Node) []*ast.MappingValueNode {
	switch m := mapping.(type) {
	case *ast.AnchorNode:
		return entries(m.Value)
	case *ast.MappingNode:
		if !m.IsFlowStyle {
			return m.Values
		}
	case *ast.MappingValueNode:
		return []*ast.MappingValueNode{m}
	}
	return nil
}

// entry is the key n of a block mapping.
func entry(mapping ast.Node, n string) *ast.MappingValueNode {
	for _, v := range entries(mapping) {
		if strings.Trim(v.Key.String(), `"'`) == n {
			return v
		}
	}
	return nil
}

func indentOf(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }

// cut removes the block that starts on line at (from 0): that line and what
// is written deeper below it. Comments and blank lines after it stay.
func cut(text string, at int) string {
	lines := strings.Split(text, "\n")
	deep, end := indentOf(lines[at]), at+1
	list := strings.HasPrefix(strings.TrimSpace(lines[at]), "-")
	for i := at + 1; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		// A list may start under its key at the key's own depth.
		if in := indentOf(lines[i]); in < deep || in == deep && (list || !strings.HasPrefix(l, "-")) {
			break
		}
		end = i + 1
	}
	return strings.Join(slices.Delete(lines, at, end), "\n")
}

// dropField removes key of a service, when it has one.
func dropField(text, service, key string) (string, error) {
	sv, err := serviceNode(text, service)
	if err != nil || child(sv, key) == nil {
		return text, err
	}
	e := entry(sv, key)
	if e == nil {
		return text, errOneLine
	}
	return cut(text, e.Key.GetToken().Position.Line-1), nil
}

// dropService removes a service.
func dropService(text, service string) (string, error) {
	root, err := composeRoot(text)
	if err != nil {
		return text, err
	}
	e := entry(child(root, "services"), service)
	if e == nil {
		return text, errOneLine
	}
	return cut(text, e.Key.GetToken().Position.Line-1), nil
}

// needsOf lists the services sv waits for (depends_on).
func needsOf(sv ast.Node) []string {
	on := child(sv, "depends_on")
	out := []string{}
	for _, i := range items(on) {
		out = append(out, scalar(i))
	}
	for n := range fields(on) {
		out = append(out, n)
	}
	return out
}

// tiedTo names the service whose network or volumes sv uses, "" for none.
func tiedTo(sv ast.Node) string {
	if of, ok := strings.CutPrefix(scalar(child(sv, "network_mode")), "service:"); ok {
		return of
	}
	for _, v := range items(child(sv, "volumes_from")) {
		if of, _, _ := strings.Cut(scalar(v), ":"); of != "container" {
			return of
		}
	}
	return ""
}

// awayProfile is the Compose profile of the services that stayed on the
// other machine. Nobody asks for it, so Compose leaves them out: their
// volumes and networks too.
const awayProfile = "not-here"

// onlyServices is the whole file with only the services in move switched on.
// on is every service that is switched on now. One that uses the network of a
// service that stays keeps its line: only the user knows what takes its place.
func onlyServices(text string, on, move []string) (string, []types.StackNote, error) {
	root, err := composeRoot(text)
	if err != nil {
		return text, nil, err
	}
	goes := func(n string) bool { return slices.Contains(move, n) }
	var notes []types.StackNote
	list := maps.Collect(fields(child(root, "services")))
	for _, n := range on {
		if of := tiedTo(list[n]); of != "" && goes(n) && !goes(of) {
			notes = append(notes, types.StackNote{Service: n, Text: "uses the network or volumes of " + of + ", which stays. Tick " + of + " too, or change that in compose.yaml below."})
		}
		var cut []string
		for _, need := range needsOf(list[n]) {
			if goes(need) != goes(n) {
				cut = append(cut, need)
			}
		}
		if len(cut) > 0 {
			notes = append(notes, types.StackNote{Service: n, Text: "starts after " + strings.Join(cut, ", ") + " today, and stops waiting for it."})
		}
		if !goes(n) {
			if text, err = switchOff(text, n); err != nil {
				return text, notes, fmt.Errorf("%s: %w", n, err)
			}
			continue
		}
		for _, need := range cut {
			if text, err = dropNeed(text, n, need); err != nil {
				return text, notes, fmt.Errorf("%s: %w", n, err)
			}
		}
	}
	notes = append(notes, types.StackNote{Text: "What moves and what stays no longer reach each other by name: where one needs the other, use the address of its machine."})
	return text, notes, nil
}

// untied is the file without the ties to what stays, only to read what is in
// it: Compose refuses it as it is.
func untied(text string, move []string) (string, error) {
	for _, n := range move {
		for {
			sv, err := serviceNode(text, n)
			if err != nil {
				return text, err
			}
			of := tiedTo(sv)
			if of == "" || slices.Contains(move, of) {
				break
			}
			key := "volumes_from"
			if scalar(child(sv, "network_mode")) == "service:"+of {
				key = "network_mode"
			}
			if text, err = dropField(text, n, key); err != nil {
				return text, err
			}
		}
	}
	return text, nil
}

// loose says which service is on and uses the network or volumes of one that
// stayed on the other machine, and the line of it. "" for none.
func loose(text string) (string, int) {
	root, err := composeRoot(text)
	if err != nil {
		return "", 0
	}
	list := maps.Collect(fields(child(root, "services")))
	away := func(n string) bool {
		return slices.ContainsFunc(items(child(list[n], "profiles")), func(p ast.Node) bool { return scalar(p) == awayProfile })
	}
	for _, n := range slices.Sorted(maps.Keys(list)) {
		of := tiedTo(list[n])
		if of == "" || away(n) || !away(of) {
			continue
		}
		key, why := "volumes_from", "the volumes of "+of
		if scalar(child(list[n], "network_mode")) == "service:"+of {
			key, why = "network_mode", "the network of "+of
		}
		line := 0
		if e := entry(list[n], key); e != nil {
			line = e.Key.GetToken().Position.Line
		}
		text := fmt.Sprintf("%s uses %s, which does not come along. Tick %s too, or change %s in compose.yaml.", n, why, of, key)
		if key == "network_mode" {
			text += fmt.Sprintf(" Without that line %s goes out by this machine's own connection, not by that of %s.", n, of)
		}
		return text, line
	}
	return "", 0
}

// holds names the services that stay and use the network or volumes of
// service: the file is refused without it.
func holds(text, service string, leaving []string) []string {
	root, err := composeRoot(text)
	if err != nil {
		return nil
	}
	var out []string
	for n, sv := range fields(child(root, "services")) {
		if !slices.Contains(leaving, n) && tiedTo(sv) == service {
			out = append(out, n)
		}
	}
	return out
}

// switchOff puts a service in awayProfile, and says why beside it. The old
// machine is not named: a name of it is what the page offers to replace.
func switchOff(text, service string) (string, error) {
	text, err := dropField(text, service, "profiles")
	if err != nil {
		return text, err
	}
	sv, err := serviceNode(text, service)
	if err != nil {
		return text, err
	}
	list := entries(sv)
	if len(list) == 0 {
		return text, errOneLine
	}
	at := list[0].Key.GetToken().Position
	line := strings.Repeat(" ", at.Column-1) + `profiles: ["` + awayProfile + `"] # it stayed on the other machine`
	return strings.Join(slices.Insert(strings.Split(text, "\n"), at.Line-1, line), "\n"), nil
}

// withoutService is the file once service left: nobody waits for it.
func withoutService(text, service string) (string, error) {
	root, err := composeRoot(text)
	if err != nil {
		return text, err
	}
	var waits []string
	for n, o := range fields(child(root, "services")) {
		if n != service && slices.Contains(needsOf(o), service) {
			waits = append(waits, n)
		}
	}
	for _, n := range waits {
		if text, err = dropNeed(text, n, service); err != nil {
			return text, err
		}
	}
	return dropService(text, service)
}

func dropNeed(text, service, need string) (string, error) {
	sv, err := serviceNode(text, service)
	if err != nil {
		return text, err
	}
	on := child(sv, "depends_on")
	if len(needsOf(sv)) == 1 {
		return dropField(text, service, "depends_on")
	}
	if e := entry(on, need); e != nil {
		return cut(text, e.Key.GetToken().Position.Line-1), nil
	}
	if l, ok := on.(*ast.SequenceNode); ok && l.IsFlowStyle {
		return setList(text, service, "depends_on", slices.DeleteFunc(needsOf(sv), func(n string) bool { return n == need }))
	} else if ok {
		for _, i := range l.Values {
			if scalar(i) == need {
				return cut(text, i.GetToken().Position.Line-1), nil
			}
		}
	}
	return text, errOneLine
}
