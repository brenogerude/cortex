// lib/portainer - reads the stacks of a Portainer server: each one's
// Compose file and variables. Read only.
package portainer

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrUntrusted: nobody vouches for the server's certificate. Portainer makes
// its own when it is installed.
var ErrUntrusted = errors.New("Portainer's certificate is its own, so nothing proves this is your Portainer")

// maxBody bounds one answer.
const maxBody = 8 << 20

// Stack is one stack Portainer deployed. Swarm and Kubernetes ones have no
// file.
type Stack struct {
	Name    string
	Compose string
	Env     []Variable
	Dir     string // where Portainer keeps its files
	Other   bool   // not a plain Compose stack
}

type Variable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Stacks reads every stack of the Portainer at base (its address in a
// browser) with an access token. insecure takes any certificate.
func Stacks(ctx context.Context, base, token string, insecure bool) ([]Stack, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("the address is like https://192.168.1.10:9443")
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.TLSClientConfig = &tls.Config{InsecureSkipVerify: insecure}
	defer t.CloseIdleConnections()
	hc := &http.Client{Transport: t, Timeout: 30 * time.Second,
		// The token goes to the address typed and nowhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string, out any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.Scheme+"://"+u.Host+strings.TrimSuffix(u.Path, "/")+"/api"+path, nil)
		if err != nil {
			return err
		}
		req.Header.Set("X-API-Key", strings.TrimSpace(token))
		res, err := hc.Do(req)
		var bad *tls.CertificateVerificationError
		if errors.As(err, &bad) {
			return ErrUntrusted
		}
		if err != nil {
			return fmt.Errorf("Portainer does not answer: %w", errors.Unwrap(err))
		}
		defer res.Body.Close()
		switch {
		case res.StatusCode == http.StatusUnauthorized, res.StatusCode == http.StatusForbidden:
			return errors.New("Portainer refused the token")
		case res.StatusCode != http.StatusOK:
			return fmt.Errorf("Portainer answered %s: is this its address?", res.Status)
		}
		if err := json.NewDecoder(io.LimitReader(res.Body, maxBody)).Decode(out); err != nil {
			return errors.New("the answer is not Portainer's: is this its address?")
		}
		return nil
	}
	var list []struct {
		ID          int `json:"Id"`
		Name        string
		Type        int // 1 Swarm, 2 Compose, 3 Kubernetes
		Env         []Variable
		ProjectPath string
	}
	if err := get("/stacks", &list); err != nil {
		return nil, err
	}
	out := []Stack{}
	for _, s := range list {
		st := Stack{Name: s.Name, Env: s.Env, Dir: s.ProjectPath, Other: s.Type != 2}
		if !st.Other {
			var f struct{ StackFileContent string }
			if err := get(fmt.Sprintf("/stacks/%d/file", s.ID), &f); err != nil {
				return nil, fmt.Errorf("%s: %w", s.Name, err)
			}
			st.Compose = f.StackFileContent
		}
		out = append(out, st)
	}
	return out, nil
}
