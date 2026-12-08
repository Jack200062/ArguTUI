package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadFileDefaultsAndAliases(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "c.yml")
	os.WriteFile(p, []byte(`
defaultInstance: b
instances:
  - name: a
    url: https://a
    token: $TEST_ARGUTUI_TOKEN
  - name: b
    server: b.example.com:443
    loginType: SSO
    readOnly: true
ui:
  refreshRate: 5s
`), 0o600)
	t.Setenv("TEST_ARGUTUI_TOKEN", "from-env")
	t.Setenv("HOME", dir)
	t.Setenv("ARGOCD_SERVER", "")
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Instances) != 2 {
		t.Fatalf("instances: %d", len(c.Instances))
	}
	a, b := c.Find("a"), c.Find("b")
	if a.Token != "from-env" || a.LoginType != LOGIN_TYPE_TOKEN {
		t.Errorf("a: %+v", a)
	}
	if b.Url != "b.example.com:443" || b.LoginType != LOGIN_TYPE_SSO || !b.ReadOnly {
		t.Errorf("b: %+v", b)
	}
	if c.UI.RefreshRate.Seconds() != 5 || c.UI.LogTail != 500 || c.DefaultInstance != "b" {
		t.Errorf("ui: %+v", c.UI)
	}
}

func TestValidate(t *testing.T) {
	c := &Config{Instances: []*Instance{{Name: "x", Url: "u", LoginType: "magic"}}}
	if err := c.Validate(); err == nil {
		t.Error("invalid login type accepted")
	}
	if err := (&Config{}).Validate(); err == nil {
		t.Error("empty config accepted")
	}
}

func TestArgoCDCLIImportAndEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", "")
	cli := filepath.Join(dir, ".config", "argocd")
	os.MkdirAll(cli, 0o700)
	os.WriteFile(filepath.Join(cli, "config"), []byte(`
contexts:
- name: dev
  server: dev.example.com
  user: dev
- name: prod
  server: prod.example.com
  user: prod
- name: core
  server: kubernetes
  user: core
current-context: prod
servers:
- server: dev.example.com
  insecure: true
- server: prod.example.com
  grpc-web-root-path: argo
- server: kubernetes
  core: true
users:
- name: dev
  auth-token: devtok
- name: prod
  auth-token: prodtok
`), 0o600)
	t.Setenv("ARGOCD_SERVER", "env.example.com")
	t.Setenv("ARGOCD_AUTH_TOKEN", "envtok")
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Instances) != 3 {
		t.Fatalf("instances: %+v", c.Instances)
	}
	if c.Instances[0].Name != "env" || c.Instances[0].Token != "envtok" {
		t.Errorf("env instance: %+v", c.Instances[0])
	}
	if c.Instances[1].Name != "prod" || c.Instances[1].GRPCWebRootPath != "argo" || c.Instances[1].Token != "prodtok" {
		t.Errorf("current context should come first: %+v", c.Instances[1])
	}
	if d := c.Find("dev"); d == nil || !d.InsecureSkipVerify || d.Source != "argocd-cli" {
		t.Errorf("dev: %+v", d)
	}
}
