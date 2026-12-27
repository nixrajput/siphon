package app

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nixrajput/siphon/internal/audit"
	"github.com/nixrajput/siphon/internal/config"
	"github.com/nixrajput/siphon/internal/driver"
	"github.com/nixrajput/siphon/internal/dumps"
	"github.com/nixrajput/siphon/internal/jobs"
	"github.com/nixrajput/siphon/internal/profile"
	"github.com/nixrajput/siphon/internal/secrets"
)

// protectGate records every profile that a verb asks for, and refuses the protected ones.
type protectGate struct {
	protected string
	asked     []string
}

var errProtected = errors.New("protected")

func (g *protectGate) Authorize(_ context.Context, _ audit.Op, effect Effect, name string) error {
	g.asked = append(g.asked, string(effect)+" "+name)
	if name == g.protected {
		return errProtected
	}
	return nil
}

// connectSpy records the profiles that a verb connects to.
type connectSpy struct{ connects []string }

func (*connectSpy) Name() string { return "fake" }
func (*connectSpy) Capabilities() driver.Capabilities {
	return driver.Capabilities{Incremental: true, NativeStream: true, CrossEngineSource: true, CrossEngineTarget: true, CDC: true}
}
func (d *connectSpy) Connect(_ context.Context, p driver.Profile) (driver.Conn, error) {
	d.connects = append(d.connects, p.Name)
	return nil, errors.New("no database in this test")
}

func gateDeps(t *testing.T, gate Gate, drv driver.Driver, a audit.Auditor) Deps {
	t.Helper()
	cfg := &config.Config{Profiles: map[string]config.ProfileConfig{
		"local": {Driver: "fake"},
		"prod":  {Driver: "fake"},
	}}
	ps := profile.New(cfg, secrets.NewResolver(secrets.Passthrough{}), func(*config.Config) error { return nil })
	cat := dumps.New(newRecordingStore())
	old := time.Now().AddDate(0, 0, -40)
	seedDump(t, cat, "dump-local", "local", old, "", "")
	seedDump(t, cat, "dump-prod", "prod", old, "", "")
	return Deps{Profiles: ps, Dumps: cat, Runner: jobs.NewRunner(), Drivers: fakeGetter{d: drv}, Auditor: a, Gate: gate}
}

// launched waits for the job, so the test sees whether an allowed verb connected.
func launched(ch <-chan jobs.Event, _ string, err error) error {
	if err != nil {
		return err
	}
	for range ch {
	}
	return nil
}

// TestGate_ProtectsTheProfileThatChanges lists every guarded verb. "local" is the
// harmless side, so a refusal can only come from the check on "prod".
func TestGate_ProtectsTheProfileThatChanges(t *testing.T) {
	ctx := context.Background()
	verbs := []struct {
		name  string
		run   func(Deps) error
		asked []string // what an allowed run asks the gate
	}{
		{"sync", func(d Deps) error {
			return launched(Sync(ctx, d, SyncOpts{From: "local", To: "prod"}))
		}, []string{"reads local", "overwrites prod"}},
		{"sync --cross-engine", func(d Deps) error {
			return launched(Sync(ctx, d, SyncOpts{From: "local", To: "prod", CrossEngine: true}))
		}, []string{"reads local", "overwrites prod"}},
		{"sync --continuous", func(d Deps) error {
			return launched(Sync(ctx, d, SyncOpts{From: "local", To: "prod", Continuous: true}))
		}, []string{"reads local", "overwrites prod"}},
		{"cdc", func(d Deps) error {
			return launched(RunCDC(ctx, d, SyncOpts{From: "local", To: "prod"}))
		}, []string{"reads local", "overwrites prod"}},
		{"sync, protected source", func(d Deps) error {
			return launched(Sync(ctx, d, SyncOpts{From: "prod", To: "local"}))
		}, []string{"reads prod", "overwrites local"}},
		{"restore", func(d Deps) error {
			return launched(Restore(ctx, d, RestoreOpts{Profile: "prod", DumpID: "dump-local"}))
		}, []string{"overwrites prod"}},
		{"backup", func(d Deps) error {
			return launched(Backup(ctx, d, BackupOpts{Profile: "prod"}))
		}, []string{"reads prod"}},
		{"prune of one profile", func(d Deps) error {
			_, err := Prune(ctx, d, PruneOpts{Profile: "prod", Policy: dumps.RetentionPolicy{MaxAge: time.Hour}, Apply: true})
			return err
		}, []string{"deletes dumps of prod"}},
		{"prune of all profiles", func(d Deps) error {
			_, err := Prune(ctx, d, PruneOpts{Policy: dumps.RetentionPolicy{MaxAge: time.Hour}, Apply: true})
			return err
		}, []string{"deletes dumps of local", "deletes dumps of prod"}},
	}
	for _, v := range verbs {
		t.Run(v.name, func(t *testing.T) {
			gate := &protectGate{protected: "prod"}
			drv := &connectSpy{}
			d := gateDeps(t, gate, drv, nil)
			if err := v.run(d); !errors.Is(err, errProtected) {
				t.Errorf("err = %v; want the gate's refusal (asked: %q)", err, gate.asked)
			}
			if len(drv.connects) != 0 {
				t.Errorf("connected to %v although the gate refused", drv.connects)
			}
			if left, _ := d.Dumps.List(ctx); len(left) != 2 {
				t.Errorf("%d dumps left; want both", len(left))
			}

			allow := &protectGate{}
			a := &fakeAuditor{}
			_ = v.run(gateDeps(t, allow, drv, a))
			slices.Sort(allow.asked) // a prune asks in plan order
			want := slices.Sorted(slices.Values(v.asked))
			if !slices.Equal(allow.asked, want) {
				t.Errorf("gate was asked %q; want %q", allow.asked, want)
			}
			if len(a.begun) != 1 || len(a.ended) != 1 {
				t.Errorf("audit begun %d, ended %d; want 1 and 1", len(a.begun), len(a.ended))
			}
		})
	}
}

// A dry run deletes nothing, and the prompt must not say that it does.
func TestGate_PruneDryRunReads(t *testing.T) {
	gate := &protectGate{}
	d := gateDeps(t, gate, &connectSpy{}, nil)
	if _, err := Prune(context.Background(), d, PruneOpts{Profile: "prod", Policy: dumps.RetentionPolicy{MaxAge: time.Hour}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Prune(context.Background(), d, PruneOpts{Policy: dumps.RetentionPolicy{MaxAge: time.Hour}}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"reads prod"}; !slices.Equal(gate.asked, want) {
		t.Errorf("gate was asked %q; want %q", gate.asked, want)
	}
}
