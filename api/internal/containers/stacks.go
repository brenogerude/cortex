// internal/containers/stacks.go - the files of the stacks Cortex deploys.
//
//	<dir>/stacks/<name>/compose.yaml
//	<dir>/stacks/<name>/.env                 (stack.env, Portainer's name, points at it)
//	<dir>/stacks/<name>/history/<job>/       what each deploy used, and its result
//
// Docker says what runs; these say what should. Folders a stack keeps beside
// its Compose file (./data) are its own and are never removed here.
package containers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"cortex/api/internal/types"
)

const (
	composeFile = "compose.yaml"
	envFile     = ".env"
	// envAlias is how files written for Portainer name their variables.
	envAlias   = "stack.env"
	historyDir = "history"
	jobFile    = "job.json"
	logFile    = "log"
	// versionsKept is how many deploys of a stack are kept.
	versionsKept = 20
)

// ErrName: Compose would refuse this as a project name.
var ErrName = errors.New("a stack's name starts with a letter or digit and has only lowercase letters, digits, - and _")

var (
	stackName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	versionID = regexp.MustCompile(`^\d{8}-\d{6}-\d{3}$`)
)

func (s *Service) stackDir(stack string) string { return filepath.Join(s.d.Dir, "stacks", stack) }

func (s *Service) versionDir(stack, id string) string {
	return filepath.Join(s.stackDir(stack), historyDir, id)
}

func (s *Service) managed(stack string) bool {
	if !stackName.MatchString(stack) {
		return false
	}
	_, err := os.Stat(filepath.Join(s.stackDir(stack), composeFile))
	return err == nil
}

// kept lists the stacks whose files are here, with their last job.
func (s *Service) kept() map[string]types.ContainerStack {
	out := map[string]types.ContainerStack{}
	list, _ := os.ReadDir(filepath.Join(s.d.Dir, "stacks"))
	for _, e := range list {
		if s.managed(e.Name()) {
			out[e.Name()] = types.ContainerStack{Managed: true, Job: s.lastJob(e.Name())}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for n, j := range s.jobs {
		v := j.view()
		if st, ok := out[n]; ok || v.State == "running" {
			st.Job = &v
			out[n] = st
		}
	}
	return out
}

// jobOf is the last job of this run of Cortex on a stack, nil when none.
func (s *Service) jobOf(stack string) *types.StackJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[stack]
	if j == nil {
		return nil
	}
	v := j.view()
	return &v
}

// Files is what a stack is deployed from.
func (s *Service) Files(stack string) (types.StackFiles, error) {
	if !s.managed(stack) {
		return types.StackFiles{}, ErrNotFound
	}
	return readFiles(s.stackDir(stack))
}

func readFiles(dir string) (types.StackFiles, error) {
	compose, err := os.ReadFile(filepath.Join(dir, composeFile))
	if err != nil {
		return types.StackFiles{}, err
	}
	env, err := os.ReadFile(filepath.Join(dir, envFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return types.StackFiles{}, err
	}
	return types.StackFiles{Compose: string(compose), Env: string(env)}, nil
}

func writeFiles(dir string, f types.StackFiles) error {
	if err := writeFile(filepath.Join(dir, composeFile), []byte(f.Compose)); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, envFile), []byte(f.Env)); err != nil {
		return err
	}
	alias := filepath.Join(dir, envAlias)
	if _, err := os.Lstat(alias); errors.Is(err, fs.ErrNotExist) {
		return os.Symlink(envFile, alias)
	}
	return nil
}

// versions lists the job ids of a stack's history, newest first.
func (s *Service) versions(stack string) []string {
	list, _ := os.ReadDir(filepath.Join(s.stackDir(stack), historyDir))
	out := []string{}
	for _, e := range list {
		if versionID.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	slices.Reverse(out)
	return out
}

func (s *Service) readJob(stack, id string) (types.StackJob, error) {
	var j types.StackJob
	b, err := os.ReadFile(filepath.Join(s.versionDir(stack, id), jobFile))
	if err != nil {
		return j, err
	}
	return j, json.Unmarshal(b, &j)
}

func (s *Service) writeJob(j types.StackJob) {
	b, err := json.Marshal(j)
	if err == nil {
		err = writeFile(filepath.Join(s.versionDir(j.Stack, j.ID), jobFile), b)
	}
	if err != nil {
		log.Printf("containers: %s: %v", j.Stack, err)
	}
}

func (s *Service) lastJob(stack string) *types.StackJob {
	for _, id := range s.versions(stack) {
		if j, err := s.readJob(stack, id); err == nil {
			return &j
		}
	}
	return nil
}

// History lists the versions of a stack that were deployed.
func (s *Service) History(stack string) (types.StackHistory, error) {
	if !s.managed(stack) {
		return types.StackHistory{}, ErrNotFound
	}
	out := types.StackHistory{Versions: []types.StackJob{}}
	for _, id := range s.versions(stack) {
		if j, err := s.readJob(stack, id); err == nil {
			out.Versions = append(out.Versions, j)
		}
	}
	return out, nil
}

// Version is one deployed version in full.
func (s *Service) Version(stack, id string) (types.StackVersion, error) {
	if !s.managed(stack) || !versionID.MatchString(id) {
		return types.StackVersion{}, ErrNotFound
	}
	f, err := readFiles(s.versionDir(stack, id))
	if errors.Is(err, fs.ErrNotExist) {
		return types.StackVersion{}, ErrNotFound
	}
	return types.StackVersion{Compose: f.Compose, Env: f.Env, Log: s.versionLog(stack, id)}, err
}

func (s *Service) versionLog(stack, id string) []string {
	b, _ := os.ReadFile(filepath.Join(s.versionDir(stack, id), logFile))
	if len(b) == 0 {
		return []string{}
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

// save keeps f as the stack's files and as version id.
func (s *Service) save(stack, id string, f types.StackFiles) error {
	if err := writeFiles(s.versionDir(stack, id), f); err != nil {
		return err
	}
	if err := writeFiles(s.stackDir(stack), f); err != nil {
		return err
	}
	if v := s.versions(stack); len(v) > versionsKept {
		for _, old := range v[versionsKept:] {
			if err := os.RemoveAll(s.versionDir(stack, old)); err != nil {
				return err
			}
		}
	}
	return nil
}

// forgetFiles removes what Cortex keeps of a stack, and its folder only when
// nothing else is in it.
func (s *Service) forgetFiles(stack string) error {
	dir := s.stackDir(stack)
	for _, f := range []string{composeFile, envFile, envAlias, historyDir} {
		if err := os.RemoveAll(filepath.Join(dir, f)); err != nil {
			return err
		}
	}
	if list, err := os.ReadDir(dir); err == nil && len(list) == 0 {
		return os.Remove(dir)
	}
	return nil
}

// parseEnv reads the variables of a .env file.
func parseEnv(text string) map[string]string {
	out := map[string]string{}
	for _, l := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(l), "export "), "=")
		if ok && !strings.HasPrefix(k, "#") {
			out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return out
}

// secretValues lists the secret ones of vars, longest first, so one that
// contains another is taken out whole.
func secretValues(vars ...map[string]string) []string {
	seen := map[string]bool{}
	for _, m := range vars {
		for k, v := range m {
			if isSecret(k, v) && len(v) >= 6 {
				seen[v] = true
				if u := userinfo.FindStringSubmatch(v); u != nil {
					seen[u[1]] = true
				}
			}
		}
	}
	return slices.SortedFunc(maps.Keys(seen), func(a, b string) int { return len(b) - len(a) })
}

func scrub(text string, secrets []string) string {
	for _, v := range secrets {
		text = strings.ReplaceAll(text, v, masked)
	}
	return text
}

func checkName(stack string) error {
	if !stackName.MatchString(stack) {
		return fmt.Errorf("%q: %w", stack, ErrName)
	}
	return nil
}
