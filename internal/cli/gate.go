package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/nixrajput/siphon/internal/app"
	"github.com/nixrajput/siphon/internal/audit"
	"github.com/nixrajput/siphon/internal/config"
	"github.com/nixrajput/siphon/internal/errs"
	"github.com/nixrajput/siphon/internal/secrets"
	"github.com/nixrajput/siphon/internal/twofactor"
)

// promptGate implements app.Gate by enforcing a profile's group policy before a
// destructive op: ConfirmDestructive prompts the operator to retype the profile
// name, and Require2FA prompts for a TOTP code verified against the group's
// shared secret. Both read from in / write to out, so the gate is wired with the
// command's stdin/stdout (and can be driven by a scripted reader in tests).
//
// A profile with no group, or a group with neither flag, authorizes silently.
type promptGate struct {
	cfg *config.Config
	res *secrets.Resolver
	in  *bufio.Reader // single shared reader so scripted "name\ncode\n" isn't split
	fd  int           // stdin fd for no-echo TOTP; -1 when stdin is not a terminal
	out io.Writer
	now func() time.Time // TOTP clock; defaults to time.Now
}

// newPromptGate builds a gate from config + a secret resolver, prompting on in
// and reporting on out. When in is an *os.File on a terminal, the TOTP code is
// read with echo disabled; otherwise (tests, pipes) it falls back to the reader.
func newPromptGate(cfg *config.Config, res *secrets.Resolver, in io.Reader, out io.Writer) *promptGate {
	fd := -1
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fd = int(f.Fd())
	}
	return &promptGate{cfg: cfg, res: res, in: bufio.NewReader(in), fd: fd, out: out, now: time.Now}
}

func (g *promptGate) Authorize(_ context.Context, op audit.Op, effect app.Effect, profile string) error {
	grp, err := g.policy(effect, profile)
	if err != nil {
		return err
	}
	if grp.ConfirmDestructive {
		if err := g.confirmName(op, effect, profile); err != nil {
			return err
		}
	}
	if grp.Require2FA {
		if err := g.confirmTOTP(op, effect, profile, grp.TOTPSecret); err != nil {
			return err
		}
	}
	return nil
}

// tuiGate refuses what promptGate would ask. The TUI owns the terminal, so a prompt
// stays invisible there and never gets its answer.
type tuiGate struct{ *promptGate }

func (g tuiGate) Authorize(_ context.Context, _ audit.Op, effect app.Effect, profile string) error {
	grp, err := g.policy(effect, profile)
	if err == nil && (grp.ConfirmDestructive || grp.Require2FA) {
		err = &errs.Error{Op: "gate", Code: errs.CodeUser, Cause: errs.ErrNeedsTerminal, Hint: fmt.Sprintf("profile %q is protected", profile)}
	}
	return err
}

// policy returns the rules of profile's group. A group that the config does not define
// stops every operation that changes something, because its protection is missing.
func (g *promptGate) policy(effect app.Effect, profile string) (config.GroupConfig, error) {
	problem := unknownGroup(g.cfg, profile)
	if problem == "" {
		return g.cfg.Groups[g.cfg.Profiles[profile].Group], nil
	}
	if effect == app.EffectReads {
		_, _ = fmt.Fprintln(g.out, "warning: "+problem)
		return config.GroupConfig{}, nil
	}
	return config.GroupConfig{}, &errs.Error{Op: "gate", Code: errs.CodeUser, Hint: problem + " Correct the group, or remove it from the profile."}
}

// unknownGroup describes the problem if profile names a group that cfg does not define.
func unknownGroup(cfg *config.Config, profile string) string {
	group := cfg.Profiles[profile].Group
	if _, ok := cfg.Groups[group]; ok || group == "" {
		return ""
	}
	known := "The config defines no groups."
	if len(cfg.Groups) > 0 {
		known = "Known groups: " + strings.Join(slices.Sorted(maps.Keys(cfg.Groups)), ", ") + "."
	}
	return fmt.Sprintf("profile %q is in the group %q, but the config does not define it, so nothing protects the profile. %s", profile, group, known)
}

// warnUnknownGroup is for the commands that only read and do not reach the gate.
func warnUnknownGroup(c *cobra.Command, deps app.Deps, profile string) {
	if problem := unknownGroup(deps.Gate.(*promptGate).cfg, profile); problem != "" {
		_, _ = fmt.Fprintln(c.ErrOrStderr(), "warning: "+problem)
	}
}

func (g *promptGate) confirmName(op audit.Op, effect app.Effect, profile string) error {
	_, _ = fmt.Fprintf(g.out, "%s %s %q. Type the profile name to confirm: ", op, effect, profile)
	line, _ := g.in.ReadString('\n')
	if strings.TrimSpace(line) != profile {
		return &errs.Error{Op: "gate", Code: errs.CodeUser, Hint: fmt.Sprintf("confirmation did not match the profile name %q; aborted", profile)}
	}
	return nil
}

func (g *promptGate) confirmTOTP(op audit.Op, effect app.Effect, profile, secretRef string) error {
	secret, err := g.res.Resolve(secretRef)
	if err != nil || strings.TrimSpace(secret) == "" {
		return &errs.Error{Op: "gate", Code: errs.CodeUser, Hint: "group requires 2FA but its totp_secret is unset or unresolvable"}
	}
	_, _ = fmt.Fprintf(g.out, "%s %s %q. Enter your 6-digit 2FA code: ", op, effect, profile)
	line, err := g.readSecretLine()
	if err != nil {
		return &errs.Error{Op: "gate", Code: errs.CodeUser, Cause: err, Hint: "could not read 2FA code"}
	}
	ok, err := twofactor.Verify(secret, line, g.now())
	if err != nil {
		return &errs.Error{Op: "gate", Code: errs.CodeUser, Cause: err, Hint: "invalid TOTP secret configured for this group"}
	}
	if !ok {
		return &errs.Error{Op: "gate", Code: errs.CodeUser, Hint: "incorrect 2FA code; aborted"}
	}
	return nil
}

// readSecretLine reads the 2FA code. On a terminal it reads with echo disabled
// (so the code is not shown on screen, preserving the second factor); otherwise
// — tests, pipes — it reads a line from the shared buffered reader.
func (g *promptGate) readSecretLine() (string, error) {
	if g.fd >= 0 {
		b, err := term.ReadPassword(g.fd)
		_, _ = fmt.Fprintln(g.out) // ReadPassword leaves the cursor on the prompt line
		return string(b), err
	}
	return g.in.ReadString('\n')
}

// compile-time assertion that promptGate satisfies the app.Gate seam.
var _ app.Gate = (*promptGate)(nil)
