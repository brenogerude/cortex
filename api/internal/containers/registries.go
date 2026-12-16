// internal/containers/registries.go - logins to private registries, in
// Docker's own file format so its CLI and Compose read them too. The folder
// is Cortex's: the user's own ~/.docker is not touched.
package containers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"cortex/api/internal/types"
)

// registryFile is Docker's own name for the file that holds logins.
const registryFile = "config.json"

// hubServer is Docker Hub's name in that file.
const hubServer = "https://index.docker.io/v1/"

// hub is what the page calls it.
const hub = "docker.io"

var registryHost = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$`)

func (s *Service) registryDir() string { return filepath.Join(s.d.Dir, "docker") }

type registryLogin struct {
	Auth  string `json:"auth"` // user:password, base64
	Token string `json:"identitytoken,omitempty"`
}

type registryConfig struct {
	Auths map[string]registryLogin `json:"auths"`
	// A Docker config of its own hides the plugins kept in the user's.
	Plugins []string `json:"cliPluginsExtraDirs,omitempty"`
}

func (s *Service) readRegistries() (registryConfig, error) {
	v := registryConfig{}
	b, err := os.ReadFile(filepath.Join(s.registryDir(), registryFile))
	if err == nil {
		err = json.Unmarshal(b, &v)
	}
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if v.Auths == nil {
		v.Auths = map[string]registryLogin{}
	}
	return v, err
}

func registryServer(host string) string {
	if host == hub {
		return hubServer
	}
	return host
}

// Registries lists the logins kept, without their passwords.
func (s *Service) Registries() (types.ContainerRegistries, error) {
	out := types.ContainerRegistries{Registries: []types.ContainerRegistry{}}
	s.files.Lock()
	v, err := s.readRegistries()
	s.files.Unlock()
	for host, l := range v.Auths {
		b, _ := base64.StdEncoding.DecodeString(l.Auth)
		user, _, _ := strings.Cut(string(b), ":")
		if host == hubServer {
			host = hub
		}
		out.Registries = append(out.Registries, types.ContainerRegistry{Host: host, User: user})
	}
	slices.SortFunc(out.Registries, func(a, b types.ContainerRegistry) int { return strings.Compare(a.Host, b.Host) })
	return out, err
}

// AddRegistry keeps a login once the registry took it.
func (s *Service) AddRegistry(ctx context.Context, l types.RegistryLogin, from string) error {
	host := strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(l.Host)), "https://"), "/")
	if !registryHost.MatchString(host) {
		return errors.New("a registry is named like ghcr.io or 192.168.1.10:5000")
	}
	if l.User == "" || l.Password == "" || strings.Contains(l.User, ":") {
		return errors.New("give a user name and a password or token")
	}
	if err := s.readable(ctx); err != nil {
		return err
	}
	token, err := s.d.Client.Login(ctx, registryServer(host), l.User, l.Password)
	if err != nil {
		return errors.New(scrub(err.Error(), []string{l.Password}))
	}
	keep := registryLogin{Auth: base64.StdEncoding.EncodeToString([]byte(l.User + ":" + l.Password))}
	if token != "" {
		keep = registryLogin{Auth: base64.StdEncoding.EncodeToString([]byte(l.User + ":")), Token: token}
	}
	err = s.changeRegistries(func(v *registryConfig) { v.Auths[registryServer(host)] = keep })
	s.note("add registry", host, "", from, err)
	return err
}

func (s *Service) RemoveRegistry(host, from string) error {
	found := false
	err := s.changeRegistries(func(v *registryConfig) {
		_, found = v.Auths[registryServer(host)]
		delete(v.Auths, registryServer(host))
	})
	if err == nil && !found {
		return ErrNotFound
	}
	s.note("remove registry", host, "", from, err)
	return err
}

func (s *Service) changeRegistries(f func(*registryConfig)) error {
	s.files.Lock()
	defer s.files.Unlock()
	v, err := s.readRegistries()
	if err != nil {
		return err
	}
	f(&v)
	v.Plugins = nil
	if home, err := os.UserHomeDir(); err == nil {
		dir := filepath.Join(home, ".docker", "cli-plugins")
		if _, err := os.Stat(dir); err == nil {
			v.Plugins = []string{dir}
		}
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(s.registryDir(), registryFile), b)
}
