package cli

import (
	"context"
	"encoding/base32"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nixrajput/siphon/internal/app"
	"github.com/nixrajput/siphon/internal/audit"
	"github.com/nixrajput/siphon/internal/config"
	"github.com/nixrajput/siphon/internal/errs"
	"github.com/nixrajput/siphon/internal/secrets"
	"github.com/nixrajput/siphon/internal/twofactor"
)

func gateCfg(group config.GroupConfig) *config.Config {
	return &config.Config{
		Profiles: map[string]config.ProfileConfig{
			"prod":    {Name: "prod", Group: "critical"},
			"sandbox": {Name: "sandbox"}, // no group
		},
		Groups: map[string]config.GroupConfig{"critical": group},
	}
}

func newGate(cfg *config.Config, in string, now time.Time) *promptGate {
	g := newPromptGate(cfg, secrets.NewResolver(secrets.Env{}, secrets.Passthrough{}),
		strings.NewReader(in), &strings.Builder{})
	g.now = func() time.Time { return now }
	return g
}

func TestGate_NoGroupAuthorizesSilently(t *testing.T) {
	g := newGate(gateCfg(config.GroupConfig{ConfirmDestructive: true}), "", time.Now())
	if err := g.Authorize(context.Background(), audit.OpBackup, app.EffectReads, "sandbox"); err != nil {
		t.Errorf("ungrouped profile gated: %v", err)
	}
}

func TestGate_ConfirmDestructive(t *testing.T) {
	cfg := gateCfg(config.GroupConfig{ConfirmDestructive: true})

	// Correct confirmation (types the profile name) passes.
	if err := newGate(cfg, "prod\n", time.Now()).Authorize(context.Background(), audit.OpRestore, app.EffectOverwrites, "prod"); err != nil {
		t.Errorf("correct confirmation rejected: %v", err)
	}
	// Wrong confirmation blocks.
	if err := newGate(cfg, "nope\n", time.Now()).Authorize(context.Background(), audit.OpRestore, app.EffectOverwrites, "prod"); err == nil {
		t.Error("wrong confirmation was allowed through")
	}
}

func TestGate_PromptNamesProfileAndEffect(t *testing.T) {
	var out strings.Builder
	g := newPromptGate(gateCfg(config.GroupConfig{ConfirmDestructive: true}), nil, strings.NewReader(""), &out)
	// An empty stdin is a run without a terminal: it must refuse.
	err := g.Authorize(context.Background(), audit.OpSync, app.EffectOverwrites, "prod")
	if err == nil {
		t.Error("an empty stdin was accepted as a confirmation")
	}
	if want := `sync overwrites "prod". Type the profile name to confirm: `; out.String() != want {
		t.Errorf("prompt = %q; want %q", out.String(), want)
	}
}

func TestGate_Require2FA(t *testing.T) {
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	cfg := gateCfg(config.GroupConfig{Require2FA: true, TOTPSecret: secret})
	now := time.Unix(10_000, 0)
	good := totpAt(t, secret, now)

	if err := newGate(cfg, good+"\n", now).Authorize(context.Background(), audit.OpSync, app.EffectOverwrites, "prod"); err != nil {
		t.Errorf("valid TOTP rejected: %v", err)
	}
	if err := newGate(cfg, "000000\n", now).Authorize(context.Background(), audit.OpSync, app.EffectOverwrites, "prod"); err == nil {
		t.Error("wrong TOTP was allowed through")
	}
}

func TestGate_ConfirmAndRequire2FA_SharedReader(t *testing.T) {
	// Both gates enabled: the name and the TOTP code arrive on one piped stdin
	// ("prod\n<code>\n"). A single shared reader must not swallow the code while
	// reading the name (the bug a per-prompt reader would cause).
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	cfg := gateCfg(config.GroupConfig{ConfirmDestructive: true, Require2FA: true, TOTPSecret: secret})
	now := time.Unix(20_000, 0)
	code := totpAt(t, secret, now)

	if err := newGate(cfg, "prod\n"+code+"\n", now).Authorize(context.Background(), audit.OpRestore, app.EffectOverwrites, "prod"); err != nil {
		t.Errorf("scripted name+code rejected (reader split the input?): %v", err)
	}
}

func TestGate_Require2FA_MissingSecret(t *testing.T) {
	cfg := gateCfg(config.GroupConfig{Require2FA: true}) // no TOTPSecret
	if err := newGate(cfg, "123456\n", time.Now()).Authorize(context.Background(), audit.OpSync, app.EffectOverwrites, "prod"); err == nil {
		t.Error("require_2fa with no secret should fail closed (block), not pass")
	}
}

// totpAt returns a valid code for secret at now using the package's generator.
func totpAt(t *testing.T, secret string, now time.Time) string {
	t.Helper()
	code, err := twofactor.Generate(secret, now)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	return code
}

// A group that the config does not define must not remove the protection silently.
func TestGate_UnknownGroup(t *testing.T) {
	cfg := gateCfg(config.GroupConfig{ConfirmDestructive: true})
	cfg.Profiles["typo"] = config.ProfileConfig{Name: "typo", Group: "Critical"}
	for _, effect := range []app.Effect{app.EffectOverwrites, app.EffectDeletesDumps} {
		err := newGate(cfg, "typo\n", time.Now()).Authorize(context.Background(), audit.OpSync, effect, "typo")
		for _, want := range []string{`"typo"`, `"Critical"`, "critical"} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: err = %v; want it to contain %s", effect, err, want)
			}
		}
	}

	var out strings.Builder
	g := newPromptGate(cfg, nil, strings.NewReader(""), &out)
	if err := g.Authorize(context.Background(), audit.OpBackup, app.EffectReads, "typo"); err != nil {
		t.Errorf("a read stopped: %v", err)
	}
	if !strings.Contains(out.String(), `warning: profile "typo" is in the group "Critical"`) {
		t.Errorf("output = %q; want a warning", out.String())
	}
}

// Without any group in the config, siphon used to build no gate at all.
func TestUnknownGroup_CLI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SIPHON_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	const body = "profiles:\n  prod: {driver: postgres, host: 127.0.0.1, port: 1, group: Critical}\n  local: {driver: postgres, host: 127.0.0.1, port: 1}\n"
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, error) {
		var out, errb strings.Builder
		root := NewRoot(&out, &errb)
		root.SetArgs(args)
		err := root.Execute()
		return errb.String(), err
	}
	for _, args := range [][]string{{"profile", "list"}, {"profile", "show", "prod"}} {
		if stderr, err := run(args...); err != nil || !strings.Contains(stderr, `the group "Critical"`) {
			t.Errorf("%v: err = %v, stderr = %q; want a warning", args, err, stderr)
		}
	}
	if stderr, _ := run("profile", "show", "local"); stderr != "" {
		t.Errorf("profile without a group: stderr = %q", stderr)
	}
	if _, err := run("sync", "local", "prod"); err == nil || !strings.Contains(err.Error(), "defines no groups") {
		t.Errorf("sync into a profile with an unknown group: err = %v", err)
	}
}

// The TUI owns the terminal, so its gate must answer without a prompt.
func TestTUIGate(t *testing.T) {
	cfg := gateCfg(config.GroupConfig{ConfirmDestructive: true})
	cfg.Profiles["typo"] = config.ProfileConfig{Group: "Critical"}
	var out strings.Builder
	g := tuiGate{newPromptGate(cfg, nil, strings.NewReader("prod\n"), &out)}
	ctx := context.Background()
	if err := g.Authorize(ctx, audit.OpBackup, app.EffectReads, "prod"); !errors.Is(err, errs.ErrNeedsTerminal) {
		t.Errorf("protected profile: err = %v; want ErrNeedsTerminal", err)
	}
	if err := g.Authorize(ctx, audit.OpRestore, app.EffectOverwrites, "typo"); err == nil {
		t.Error("restore into a profile with an unknown group was allowed")
	}
	if err := g.Authorize(ctx, audit.OpRestore, app.EffectOverwrites, "sandbox"); err != nil {
		t.Errorf("unprotected profile: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("the gate wrote %q over the TUI", out.String())
	}
}
