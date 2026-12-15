// internal/containers/secrets.go - what of a container's record is secret.
// A value is found by its name (DB_PASSWORD), by its shape (a URL with a
// password in it) or by the flag before it (--token x), then taken out of
// the whole record: it may show up again in its command or health check.
package containers

import (
	"bytes"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"cortex/api/internal/types"
)

// masked stands in for a secret value.
const masked = "********"

var (
	secretName = regexp.MustCompile(`(?i)(pass(wd|word|phrase)?|secret|token|api_?key|private_?key|access_?key|credential|auth|_key|^key|_pwd|^pwd_)`)
	// userinfo finds a password inside a URL: scheme://user:password@host.
	userinfo = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s/:@]*:([^\s/@]+)@`)
	// secretFlag is a command flag whose value is secret.
	secretFlag = regexp.MustCompile(`(?i)^--?[a-z0-9-]*(pass(wd|word|phrase)?|secret|token|api-?key|private-?key|auth)[a-z0-9-]*$`)
)

func isSecret(name, value string) bool {
	return value != "" && (secretName.MatchString(name) || userinfo.MatchString(value))
}

// secretsOf lists every secret value of r, longest first, so one that
// contains another is taken out whole.
func secretsOf(r record) []string {
	seen := map[string]bool{}
	add := func(v string) {
		// A short word (true, admin) is no secret and would blank the rest
		// of the record with it.
		if len(v) >= 6 {
			seen[v] = true
		}
	}
	for _, e := range r.Config.Env {
		if k, v, _ := strings.Cut(e, "="); isSecret(k, v) {
			add(v)
			if m := userinfo.FindStringSubmatch(v); m != nil {
				add(m[1])
			}
		}
	}
	for _, args := range [][]string{append([]string{r.Path}, r.Args...), r.Config.Cmd, r.Config.Entrypoint} {
		for i, a := range args {
			if flag, v, ok := strings.Cut(a, "="); ok && secretFlag.MatchString(flag) {
				add(v)
			} else if secretFlag.MatchString(a) && i+1 < len(args) {
				add(args[i+1])
			}
			if m := userinfo.FindStringSubmatch(a); m != nil {
				add(m[1])
			}
		}
	}
	out := make([]string, 0, len(seen))
	for v := range seen {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

// hide takes every secret out of v, a decoded JSON value.
func hide(v any, secrets []string) any {
	switch x := v.(type) {
	case string:
		for _, s := range secrets {
			x = strings.ReplaceAll(x, s, masked)
		}
		// A variable's short secret value is not in secrets; its name is
		// enough to hide it here.
		if k, val, ok := strings.Cut(x, "="); ok && !strings.ContainsAny(k, " \t/") && isSecret(k, val) {
			return k + "=" + masked
		}
		return x
	case []any:
		for i := range x {
			x[i] = hide(x[i], secrets)
		}
	case map[string]any:
		for k := range x {
			if s, ok := x[k].(string); ok && secretLabel(k, s) {
				x[k] = masked
				continue
			}
			x[k] = hide(x[k], secrets)
		}
	}
	return v
}

// secretLabel is a label (the only free-form keys of a record, with a dot
// or dash in them) whose value is secret.
func secretLabel(key, value string) bool {
	return strings.ContainsAny(key, ".-_") && isSecret(key, value)
}

// detail builds the sheet's record. raw is the engine's own answer.
func detail(r record, raw json.RawMessage) (types.ContainerDetail, error) {
	secrets := secretsOf(r)
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var full any
	if err := dec.Decode(&full); err != nil {
		return types.ContainerDetail{}, err
	}
	var text bytes.Buffer
	enc := json.NewEncoder(&text)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(hide(full, secrets)); err != nil {
		return types.ContainerDetail{}, err
	}
	out := types.ContainerDetail{
		ID: r.ID, User: r.Config.User, Privileged: r.HostConfig.Privileged, Restart: restart(r), Env: []types.ContainerEnv{},
		StartedAt: when(r.State.StartedAt), FinishedAt: when(r.State.FinishedAt), Inspect: strings.TrimSpace(text.String()),
	}
	cmd := make([]string, 0, len(r.Args)+1)
	for _, a := range append([]string{r.Path}, r.Args...) {
		a, _ = hide(a, secrets).(string)
		if a == "" || strings.ContainsAny(a, " \t\n\"'") {
			a = strconv.Quote(a)
		}
		cmd = append(cmd, a)
	}
	out.Command = strings.Join(cmd, " ")
	for _, e := range r.Config.Env {
		k, v, _ := strings.Cut(e, "=")
		if isSecret(k, v) {
			out.Env = append(out.Env, types.ContainerEnv{Name: k, Secret: true})
			continue
		}
		v, _ = hide(v, secrets).(string)
		out.Env = append(out.Env, types.ContainerEnv{Name: k, Value: v})
	}
	sort.Slice(out.Env, func(i, j int) bool { return out.Env[i].Name < out.Env[j].Name })
	return out, nil
}

func restart(r record) string {
	p := r.HostConfig.RestartPolicy
	if p.Name == "" {
		return "no"
	}
	if p.Name == "on-failure" && p.MaximumRetryCount > 0 {
		return p.Name + ":" + strconv.Itoa(p.MaximumRetryCount)
	}
	return p.Name
}

// when is a time the engine recorded, "" for its zero time (never).
func when(t string) string {
	at, err := time.Parse(time.RFC3339Nano, t)
	if err != nil || at.Year() <= 1 {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}
