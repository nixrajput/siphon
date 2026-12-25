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
