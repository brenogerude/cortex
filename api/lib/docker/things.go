// lib/docker/things.go - images, volumes and networks, and logging in to a
// registry.
package docker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
)

// Image is one entry of the image list.
type Image struct {
	ID      string   `json:"Id"`
	Tags    []string `json:"RepoTags"`
	Digests []string `json:"RepoDigests"`
	Size    int64    `json:"Size"`
	Created int64    `json:"Created"` // Unix seconds
}

func (c *Client) Images(ctx context.Context) ([]Image, error) {
	var out []Image
	err := c.versioned(ctx, "/images/json", nil, &out)
	return out, err
}

// RemoveImage takes one tag away, or an image by its id. Without force, the
// engine refuses an image a container uses.
func (c *Client) RemoveImage(ctx context.Context, ref string) error {
	return c.drop(ctx, "/images/"+ref)
}

// RemoteDigest is the content a registry has under ref now. The engine asks
// it; nothing is downloaded. auth is a login as the engine takes it, or "".
func (c *Client) RemoteDigest(ctx context.Context, ref, auth string) (string, error) {
	v, err := c.Remote(ctx, ref, auth)
	return v.Digest, err
}

// Remote is what a registry has under a name: its content, and the CPU types
// it is made for ("linux/arm64").
type Remote struct {
	Digest    string
	Platforms []string
}

func (c *Client) Remote(ctx context.Context, ref, auth string) (Remote, error) {
	var out Remote
	p, err := c.prefix(ctx)
	if err != nil {
		return out, err
	}
	u := url.URL{Scheme: "http", Host: "docker", Path: p + "/distribution/" + ref + "/json"}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return out, err
	}
	if auth != "" {
		req.Header.Set("X-Registry-Auth", auth)
	}
	res, err := c.send(req)
	if err != nil {
		return out, err
	}
	defer res.Body.Close()
	var v struct {
		Descriptor struct{ Digest string }
		Platforms  []struct{ OS, Architecture string }
	}
	err = json.NewDecoder(io.LimitReader(res.Body, maxBody)).Decode(&v)
	out.Digest = v.Descriptor.Digest
	for _, p := range v.Platforms {
		out.Platforms = append(out.Platforms, p.OS+"/"+p.Architecture)
	}
	return out, err
}

// Volume is one entry of the volume list.
type Volume struct {
	Name      string            `json:"Name"`
	Driver    string            `json:"Driver"`
	Path      string            `json:"Mountpoint"`
	CreatedAt string            `json:"CreatedAt"`
	Labels    map[string]string `json:"Labels"`
	Options   map[string]string `json:"Options"`             // of its driver: an NFS share has some
	Usage     *VolumeUsage      `json:"UsageData,omitempty"` // only from VolumeSizes
}

// VolumeUsage is a volume's size; -1 when the engine cannot tell.
type VolumeUsage struct {
	Size int64 `json:"Size"`
}

func (c *Client) Volumes(ctx context.Context) ([]Volume, error) {
	var out struct{ Volumes []Volume }
	err := c.versioned(ctx, "/volumes", nil, &out)
	return out.Volumes, err
}

// VolumeSizes measures every volume. The engine walks their files: slow.
func (c *Client) VolumeSizes(ctx context.Context) (map[string]int64, error) {
	var v struct{ Volumes []Volume }
	if err := c.versioned(ctx, "/system/df", url.Values{"type": {"volume"}}, &v); err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, vol := range v.Volumes {
		if vol.Usage != nil && vol.Usage.Size >= 0 {
			out[vol.Name] = vol.Usage.Size
		}
	}
	return out, nil
}

func (c *Client) CreateVolume(ctx context.Context, name string) error {
	return c.tell(ctx, "/volumes/create", map[string]any{"Name": name}, nil)
}

// RemoveVolume deletes a volume and its data; the engine refuses one a
// container has.
func (c *Client) RemoveVolume(ctx context.Context, name string) error {
	return c.drop(ctx, "/volumes/"+name)
}

// Network is one entry of the network list.
type Network struct {
	ID       string            `json:"Id"`
	Name     string            `json:"Name"`
	Driver   string            `json:"Driver"`
	Internal bool              `json:"Internal"`
	Labels   map[string]string `json:"Labels"`
	IPAM     struct {
		Config []struct {
			Subnet string `json:"Subnet"`
		} `json:"Config"`
	} `json:"IPAM"`
}

func (c *Client) Networks(ctx context.Context) ([]Network, error) {
	var out []Network
	err := c.versioned(ctx, "/networks", nil, &out)
	return out, err
}

// CreateNetwork makes a bridge network. subnet "" lets the engine pick one;
// an internal one has no way out.
func (c *Client) CreateNetwork(ctx context.Context, name, subnet string, internal bool) error {
	body := map[string]any{"Name": name, "Driver": "bridge", "Internal": internal}
	if subnet != "" {
		body["IPAM"] = map[string]any{"Config": []map[string]string{{"Subnet": subnet}}}
	}
	return c.tell(ctx, "/networks/create", body, nil)
}

func (c *Client) RemoveNetwork(ctx context.Context, id string) error {
	return c.drop(ctx, "/networks/"+id)
}

// Login tries a registry login. A registry may answer with a token to keep
// in the password's place.
func (c *Client) Login(ctx context.Context, server, user, password string) (token string, err error) {
	var out struct{ IdentityToken string }
	err = c.tell(ctx, "/auth", map[string]string{"username": user, "password": password, "serveraddress": server}, &out)
	return out.IdentityToken, err
}

func (c *Client) drop(ctx context.Context, path string) error {
	res, err := c.open(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	return res.Body.Close()
}

func (c *Client) tell(ctx context.Context, path string, body, out any) error {
	res, err := c.post(ctx, path, body, false)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxBody)).Decode(out); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}
