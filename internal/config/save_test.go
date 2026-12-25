package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// saveAfterChange loads body, adds one unrelated profile, saves, and returns the file.
func saveAfterChange(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("SIPHON_CONFIG_HOME", filepath.Dir(path))
	mustWrite(t, path, body)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Profiles["other"] = ProfileConfig{Driver: "postgres"}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSave_KeepsStoredValues(t *testing.T) {
	t.Setenv("PROD_PASS", "dummy-resolved-pass")
	t.Setenv("DB_PORT", "6543")
	t.Setenv("DUMPS", "/srv/dumps")
	got := saveAfterChange(t, `defaults:
  dump_dir: $DUMPS/siphon
profiles:
  literal:
    password: dummy$pw9
  ref:
    port: ${DB_PORT}
    password: ${PROD_PASS}
  env:
    password: env:PROD_PASS
`)
	for _, want := range []string{"dump_dir: $DUMPS/siphon", "password: dummy$pw9", "port: ${DB_PORT}", "password: ${PROD_PASS}", "password: env:PROD_PASS", "other:"} {
		if !strings.Contains(got, want) {
			t.Errorf("saved file lacks %q", want)
		}
	}
	if strings.Contains(got, "dummy-resolved-pass") {
		t.Error("the save wrote the value of a reference")
	}

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if v := cfg.Profiles["literal"].Password; v != "dummy$pw9" {
		t.Errorf("literal password = %q", v)
	}
	if p := cfg.Profiles["ref"]; p.Password != "dummy-resolved-pass" || p.Port != 6543 {
		t.Errorf("references resolved to %q and %d", p.Password, p.Port)
	}
	if v := cfg.Defaults.DumpDir; v != "/srv/dumps/siphon" {
		t.Errorf("dump_dir = %q", v)
	}
}

func TestSave_LiteralSurvivesAnyCharacter(t *testing.T) {
	t.Setenv("SIPHON_CONFIG_HOME", t.TempDir())
	t.Setenv("PATHX", "expanded")
	for _, v := range []string{
		"dummy$pw9", "a$PATHX", "a${PATHX}b", "a$${PATHX}", "$$", "a$$b", "${", "$", "#x", "a #b", "a: b", ": x", `q"uo'te\`,
		" lead and trail ", "pässwörd-密码", "-x", "!tag", "*a", "&a", "null", "~", "yes", "0123", "1e3", "line\nbreak", "tab\t", "%{x}", "@`",
	} {
		// The user is not a secret, so it follows the other escape rule.
		if err := Save(&Config{Profiles: map[string]ProfileConfig{"p$PATHX": {Password: v, User: v}}}); err != nil {
			t.Fatalf("%q: Save: %v", v, err)
		}
		for pass := 1; pass <= 2; pass++ {
			cfg, err := Load()
			if err != nil {
				t.Fatalf("%q: Load: %v", v, err)
			}
			if p := cfg.Profiles["p$PATHX"]; p.Password != v || p.User != v {
				t.Errorf("pass %d: stored %q; got password %q, user %q", pass, v, p.Password, p.User)
			}
			if err := Save(cfg); err != nil {
				t.Fatalf("%q: Save after Load: %v", v, err)
			}
		}
	}
}

// A reference that a profile gets through a YAML anchor must not turn into its value either.
func TestSave_KeepsAnchorsAndComments(t *testing.T) {
	t.Setenv("PROD_PASS", "dummy-resolved-pass")
	const body = `# my databases
profiles:
  prod: &prod
    host: h # primary
    password: ${PROD_PASS}
  replica:
    <<: *prod
    host: r
groups: {}
`
	got := saveAfterChange(t, body)
	for _, want := range []string{"# my databases", "# primary", "&prod", "<<: *prod"} {
		if !strings.Contains(got, want) {
			t.Errorf("saved file lacks %q", want)
		}
	}
	if strings.Contains(got, "dummy-resolved-pass") {
		t.Error("the save wrote the value of a reference")
	}

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if p := cfg.Profiles["replica"]; p.Host != "r" || p.Password != "dummy-resolved-pass" {
		t.Errorf("replica host %q, password %q", p.Host, p.Password)
	}
	delete(cfg.Profiles, "prod") // replica still needs its anchor
	if err := Save(cfg); err == nil {
		t.Error("Save removed an anchor that another profile uses")
	}
	if now, _ := os.ReadFile(Path()); string(now) != got {
		t.Error("the refused save changed the file")
	}

	if cfg, err = Load(); err != nil {
		t.Fatal(err)
	}
	delete(cfg.Profiles, "other")
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(Path()); strings.Contains(string(now), "other:") {
		t.Error("the removed profile is still in the file")
	}
}

// Version 1.0.6 replaced references before it parsed the YAML, so it accepted
// ${VAR} without quotes in a flow map, where a brace is YAML syntax.
func TestLoad_ReferencesInEveryYAMLForm(t *testing.T) {
	t.Setenv("DBH", "h1")
	t.Setenv("PW", "dummy{pw}, #1")
	t.Setenv("DB_PORT", "6543")
	t.Setenv("ON", "true")
	t.Setenv("odd-name", "odd")
	body := `defaults: {dump_dir: ${DBH}/x-${DBH}, jobs: ${DB_PORT}}
groups: {g: {require_2fa: ${ON}, totp_secret: ${PW}}}
x-list: [${DBH}, "${DBH}"]
profiles:
  flow: {driver: postgres, host: ${DBH}, port: ${DB_PORT}, password: ${PW}, database: '${DBH}'}
  short: {host: $DBH, port: $DB_PORT, password: "${PW}"}
  block:
    host: ${odd-name}.${DBH}.example
    user: |-
      ${DBH}
    database: >-
      ${DBH}
      x
    port: ${DB_PORT} # was ${OLD}
    password: ${PW}
`
	check := func(cfg *Config) {
		t.Helper()
		flow, short, block := cfg.Profiles["flow"], cfg.Profiles["short"], cfg.Profiles["block"]
		for _, c := range []struct{ name, got, want string }{
			{"dump_dir", cfg.Defaults.DumpDir, "h1/x-h1"},
			{"totp_secret", cfg.Groups["g"].TOTPSecret, "dummy{pw}, #1"},
			{"flow host", flow.Host, "h1"}, {"flow password", flow.Password, "dummy{pw}, #1"}, {"flow database", flow.Database, "h1"},
			{"short host", short.Host, "h1"}, {"short password", short.Password, "dummy{pw}, #1"},
			{"block host", block.Host, "odd.h1.example"}, {"block user", block.User, "h1"},
			{"block database", block.Database, "h1 x"}, {"block password", block.Password, "dummy{pw}, #1"},
		} {
			if c.got != c.want {
				t.Errorf("%s = %q; want %q", c.name, c.got, c.want)
			}
		}
		if flow.Port != 6543 || short.Port != 6543 || block.Port != 6543 || cfg.Defaults.Jobs != 6543 || !cfg.Groups["g"].Require2FA {
			t.Errorf("ports %d, %d, %d, jobs %d, require_2fa %v", flow.Port, short.Port, block.Port, cfg.Defaults.Jobs, cfg.Groups["g"].Require2FA)
		}
	}
	got := saveAfterChange(t, body)
	for _, want := range []string{"{driver: postgres, host: ${DBH}, port: ${DB_PORT}, password: ${PW}, database: '${DBH}'}", `[${DBH}, "${DBH}"]`, "# was ${OLD}"} {
		if !strings.Contains(got, want) {
			t.Errorf("saved file lacks %q; got:\n%s", want, got)
		}
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	check(cfg)
}

func TestSave_EscapesInAnExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("SIPHON_CONFIG_HOME", filepath.Dir(path))
	t.Setenv("PW", "expanded")
	mustWrite(t, path, "profiles: {}\n")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Profiles["p"] = ProfileConfig{User: "u$PW", Password: "x${PW}"}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	if cfg, err = Load(); err != nil {
		t.Fatal(err)
	}
	if p := cfg.Profiles["p"]; p.User != "u$PW" || p.Password != "x${PW}" {
		t.Errorf("user %q, password %q", p.User, p.Password)
	}
}

// Two profiles share one YAML node through an alias. A change of one must not change the other.
func TestSave_AliasedProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("SIPHON_CONFIG_HOME", filepath.Dir(path))
	const body = "profiles:\n    a: &a\n        host: h\n    b: *a\n"
	mustWrite(t, path, body)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Profiles["b"]
	p.Host = "new"
	cfg.Profiles["b"] = p
	if err := Save(cfg); err == nil || !strings.Contains(err.Error(), "alter other values") {
		t.Errorf("err = %v; want a refusal", err)
	}
	if now, _ := os.ReadFile(path); string(now) != body {
		t.Errorf("the refused save changed the file:\n%s", now)
	}

	// A change through an alias that only one place uses is fine.
	mustWrite(t, path, "x: &all\n    a:\n        host: h\nprofiles: *all\n")
	if cfg, err = Load(); err != nil {
		t.Fatal(err)
	}
	cfg.Profiles["c"] = ProfileConfig{Host: "h2"}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	if cfg, err = Load(); err != nil || cfg.Profiles["a"].Host != "h" || cfg.Profiles["c"].Host != "h2" {
		t.Errorf("err %v, profiles %+v", err, cfg.Profiles)
	}
}

// Version 1.0.6 expanded a profile name. It is literal now, and the file must stay usable.
func TestSave_ReferenceInAProfileName(t *testing.T) {
	got := saveAfterChange(t, "profiles:\n  ${NAME}:\n    host: h\n")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Profiles["${NAME}"].Host != "h" || !strings.Contains(got, "${NAME}:") {
		t.Errorf("profiles %+v, file:\n%s", cfg.Profiles, got)
	}
}
