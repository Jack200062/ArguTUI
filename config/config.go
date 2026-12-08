// Package config loads the ArguTUI configuration.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"
)

// LoginType is the authentication method of an instance.
type LoginType string

// Supported login types.
const (
	LOGIN_TYPE_TOKEN       LoginType = "token"
	LOGIN_TYPE_CREDENTIALS LoginType = "credentials"
	LOGIN_TYPE_SSO         LoginType = "sso"
)

// Instance is an Argo CD server ("context" in k9s terms).
type Instance struct {
	Name               string            `mapstructure:"name"`
	Url                string            `mapstructure:"url"`
	Token              string            `mapstructure:"token"`
	LoginType          LoginType         `mapstructure:"logintype"`
	Username           string            `mapstructure:"username"`
	InsecureSkipVerify bool              `mapstructure:"insecureskipverify"`
	GRPCWebRootPath    string            `mapstructure:"grpcwebrootpath"`
	Headers            map[string]string `mapstructure:"headers"`
	ReadOnly           bool              `mapstructure:"readonly"`
	// Source tells where the instance was defined (config, argocd-cli, env).
	Source string `mapstructure:"-"`
}

// UI holds user interface preferences.
type UI struct {
	// RefreshRate is the fallback polling interval when the watch stream is unavailable.
	RefreshRate time.Duration `mapstructure:"refreshrate"`
	// LogTail is the number of log lines requested initially.
	LogTail int64 `mapstructure:"logtail"`
	// Logo toggles the ASCII logo in the header.
	NoLogo bool `mapstructure:"nologo"`
	// Headless hides the header.
	Headless bool `mapstructure:"headless"`
	// DefaultFilter is applied to the application list on startup.
	DefaultFilter string `mapstructure:"defaultfilter"`
	// Mouse enables mouse support (click to select, wheel to scroll).
	Mouse bool `mapstructure:"mouse"`
	// ExpandThreshold: trees with fewer nodes are expanded by default.
	ExpandThreshold int `mapstructure:"expandthreshold"`
}

// Config is the root configuration.
type Config struct {
	DefaultInstance string      `mapstructure:"defaultinstance"`
	Instances       []*Instance `mapstructure:"instances"`
	UI              UI          `mapstructure:"ui"`
	// Path is the file the config was loaded from.
	Path string `mapstructure:"-"`
}

// DefaultPath returns ~/.config/argutui/config.yml (XDG aware).
func DefaultPath() string {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "argutui", "config.yml")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "argutui", "config.yml")
}

// ArgoCDCLIConfigPath returns the argocd CLI config location.
func ArgoCDCLIConfigPath() string {
	if p := os.Getenv("ARGOCD_CONFIG"); p != "" {
		return p
	}
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		if _, err := os.Stat(filepath.Join(d, "argocd", "config")); err == nil {
			return filepath.Join(d, "argocd", "config")
		}
	}
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, ".config", "argocd", "config")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return filepath.Join(home, ".argocd", "config")
}

// Candidates returns the config file search order.
func Candidates(explicit string) []string {
	if explicit != "" {
		return []string{explicit}
	}
	if p := os.Getenv("CONFIG_PATH"); p != "" {
		return []string{p}
	}
	if p := os.Getenv("ARGUTUI_CONFIG"); p != "" {
		return []string{p}
	}
	return []string{DefaultPath(), filepath.Join("config", "config.yml")}
}

// Load resolves the configuration. Instances from the argocd CLI config and
// from ARGOCD_SERVER/ARGOCD_AUTH_TOKEN are appended (unless names clash), so
// ArguTUI works without any configuration for users of the argocd CLI.
func Load(explicit string) (*Config, error) {
	var c *Config
	for _, p := range Candidates(explicit) {
		if _, err := os.Stat(p); err != nil {
			if explicit != "" {
				return nil, fmt.Errorf("config file %s: %w", p, err)
			}
			continue
		}
		var err error
		c, err = LoadFile(p)
		if err != nil {
			return nil, err
		}
		break
	}
	if c == nil {
		c = &Config{}
	}
	if s := os.Getenv("ARGOCD_SERVER"); s != "" {
		c.add(&Instance{Name: "env", Url: s, Token: os.Getenv("ARGOCD_AUTH_TOKEN"),
			InsecureSkipVerify: os.Getenv("ARGOCD_INSECURE") == "true", Source: "env"})
	}
	if insts, err := LoadArgoCDCLI(ArgoCDCLIConfigPath()); err == nil {
		for _, i := range insts {
			c.add(i)
		}
	}
	c.applyDefaults()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) add(i *Instance) {
	for _, e := range c.Instances {
		if e.Name == i.Name || sameServer(e.Url, i.Url) {
			return
		}
	}
	c.Instances = append(c.Instances, i)
}

func sameServer(a, b string) bool {
	norm := func(s string) string {
		s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
		return strings.TrimSuffix(s, "/")
	}
	return norm(a) == norm(b)
}

// LoadFile parses a config file.
func LoadFile(path string) (*Config, error) {
	v := viper.New()
	v.SetConfigFile(path)
	v.SetConfigType("yaml")
	if err := v.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	var c Config
	if err := v.Unmarshal(&c); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	// "server" is accepted as an alias of "url".
	for i, raw := range v.Get("instances").([]interface{}) {
		if m, ok := raw.(map[string]interface{}); ok && i < len(c.Instances) && c.Instances[i].Url == "" {
			if s, ok := m["server"].(string); ok {
				c.Instances[i].Url = s
			}
		}
	}
	for _, i := range c.Instances {
		i.Source = "config"
	}
	c.Path = path
	return &c, nil
}

func (c *Config) applyDefaults() {
	for _, inst := range c.Instances {
		if inst.LoginType == "" {
			inst.LoginType = LOGIN_TYPE_TOKEN
		}
		inst.LoginType = LoginType(strings.ToLower(string(inst.LoginType)))
		if inst.Name == "" {
			inst.Name = inst.Url
		}
		if strings.HasPrefix(inst.Token, "$") {
			inst.Token = os.Getenv(strings.TrimPrefix(inst.Token, "$"))
		}
	}
	if c.UI.RefreshRate <= 0 {
		c.UI.RefreshRate = 30 * time.Second
	}
	if c.UI.LogTail <= 0 {
		c.UI.LogTail = 500
	}
	if c.UI.ExpandThreshold <= 0 {
		c.UI.ExpandThreshold = 1500
	}
}

// Validate checks the config.
func (c *Config) Validate() error {
	if len(c.Instances) == 0 {
		return errors.New("no Argo CD instances configured: create " + DefaultPath() +
			" (see config.yml.example), log in with the argocd CLI, or set ARGOCD_SERVER and ARGOCD_AUTH_TOKEN")
	}
	for _, inst := range c.Instances {
		if inst.Url == "" {
			return fmt.Errorf("instance %q: url is required", inst.Name)
		}
		switch inst.LoginType {
		case LOGIN_TYPE_TOKEN, LOGIN_TYPE_CREDENTIALS, LOGIN_TYPE_SSO:
		default:
			return fmt.Errorf("instance %q: loginType should be one of (%s, %s, %s)", inst.Name,
				LOGIN_TYPE_TOKEN, LOGIN_TYPE_CREDENTIALS, LOGIN_TYPE_SSO)
		}
	}
	return nil
}

// Find returns the instance with the given name.
func (c *Config) Find(name string) *Instance {
	for _, i := range c.Instances {
		if i.Name == name {
			return i
		}
	}
	return nil
}

// argocd CLI config (~/.config/argocd/config)
type cliConfig struct {
	CurrentContext string `yaml:"current-context"`
	Contexts       []struct {
		Name   string `yaml:"name"`
		Server string `yaml:"server"`
		User   string `yaml:"user"`
	} `yaml:"contexts"`
	Servers []struct {
		Server          string `yaml:"server"`
		Insecure        bool   `yaml:"insecure"`
		GRPCWebRootPath string `yaml:"grpc-web-root-path"`
		Core            bool   `yaml:"core"`
		PlainText       bool   `yaml:"plain-text"`
	} `yaml:"servers"`
	Users []struct {
		Name      string `yaml:"name"`
		AuthToken string `yaml:"auth-token"`
	} `yaml:"users"`
}

// LoadArgoCDCLI imports contexts from the argocd CLI config.
func LoadArgoCDCLI(path string) ([]*Instance, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cc cliConfig
	if err := yaml.Unmarshal(b, &cc); err != nil {
		return nil, err
	}
	var out []*Instance
	for _, ctx := range cc.Contexts {
		inst := &Instance{Name: ctx.Name, Url: ctx.Server, LoginType: LOGIN_TYPE_TOKEN, Source: "argocd-cli"}
		skip := false
		for _, s := range cc.Servers {
			if s.Server == ctx.Server {
				if s.Core {
					skip = true
				}
				inst.InsecureSkipVerify = s.Insecure
				inst.GRPCWebRootPath = s.GRPCWebRootPath
				if s.PlainText && !strings.Contains(inst.Url, "://") {
					inst.Url = "http://" + inst.Url
				}
			}
		}
		for _, u := range cc.Users {
			if u.Name == ctx.User {
				inst.Token = u.AuthToken
			}
		}
		if skip {
			continue
		}
		if ctx.Name == cc.CurrentContext {
			out = append([]*Instance{inst}, out...)
		} else {
			out = append(out, inst)
		}
	}
	return out, nil
}
