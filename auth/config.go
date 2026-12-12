package auth

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
)

type Config struct {
	Users        []User      `json:"users"`
	BackendCreds Creds       `json:"-"`
	BackendTLS   *tls.Config `json:"-"`
}

type User struct {
	Name        string `json:"name"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	BearerToken string `json:"bearer_token"`

	Route
	URLMap []URLMap `json:"url_map"`
}

type URLMap struct {
	SrcPaths []string `json:"src_paths"`
	Route
}

type Route struct {
	URLPrefix           []string `json:"url_prefix"`
	LoadBalancingPolicy string   `json:"load_balancing_policy"`
	RetryStatusCodes    []int    `json:"retry_status_codes"`

	backends []*backend
	next     atomic.Uint32
}

func LoadConfig(path string) (*Config, error) {
	var c Config
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("auth config %s: %w", path, err)
	}
	defer f.Close()

	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()

	if err := dec.Decode(&c); err != nil {
		return nil, err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("auth config %s: unexpected text after the JSON", path)
	}
	if len(c.Users) == 0 {
		return nil, fmt.Errorf("auth config %s: no users", path)
	}

	seen := map[string]bool{}
	for i := range c.Users {
		u := &c.Users[i]
		if u.Username == "" && u.BearerToken == "" {
			return nil, fmt.Errorf("user %q: no username or bearer token provided", u.Name)
		}
		if u.Username != "" && u.Password == "" {
			return nil, fmt.Errorf("user %q: username needs a password", u.Name)
		}
		var keys []string
		if u.BearerToken != "" {
			keys = append(keys, "Bearer "+u.BearerToken)
		}
		if u.Username != "" {
			keys = append(keys, "Basic "+u.Username+":"+u.Password)
		}
		for _, k := range keys {
			if seen[k] {
				return nil, fmt.Errorf("user %q: another user has the same token or login", u.Name)
			}
			seen[k] = true
		}
		if len(u.URLMap) == 0 && len(u.URLPrefix) == 0 {
			return nil, fmt.Errorf("user %q: needs a url_map or a url_prefix", u.Name)
		}
		if err := u.setup(); err != nil {
			return nil, fmt.Errorf("user %q: %w", u.Name, err)
		}
		for j := range u.URLMap {
			m := &u.URLMap[j]
			if len(m.SrcPaths) == 0 {
				return nil, fmt.Errorf("user %q: url_map entry has no src_paths", u.Name)
			}
			for _, p := range m.SrcPaths {
				if !strings.HasPrefix(p, "/") {
					return nil, fmt.Errorf("user %q: src_paths entry %q must start with /", u.Name, p)
				}
			}
			if len(m.URLPrefix) == 0 {
				return nil, fmt.Errorf("user %q: url_map entry has no url_prefix", u.Name)
			}
			if err := m.setup(); err != nil {
				return nil, fmt.Errorf("user %q: %w", u.Name, err)
			}
		}
	}

	return &c, nil
}

func (r *Route) setup() error {
	switch r.LoadBalancingPolicy {
	case "", "least_loaded", "first_available":
	default:
		return fmt.Errorf("unknown policy provided for LoadBalancingPolicy %q: use least_loaded or first_available", r.LoadBalancingPolicy)
	}
	for _, s := range r.URLPrefix {
		pUrl, err := url.Parse(s)
		if err != nil {
			return err
		}
		if (pUrl.Scheme != "http" && pUrl.Scheme != "https") || pUrl.Host == "" {
			return fmt.Errorf("url_prefix %s must start with http:// or https://", s)
		}
		r.backends = append(r.backends, &backend{url: pUrl})
	}
	return nil
}
