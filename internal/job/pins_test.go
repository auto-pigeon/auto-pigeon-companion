//go:build !windows

package job

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/binding"
)

// AUCOM #58: a program Options.VerifyProgram refuses is neither asked what it
// is nor run, whatever was recorded about it before.
func TestAProgramThatFailsVerificationIsNeverRun(t *testing.T) {
	rig := newCompatRig(t, true, acceptModern, 10)
	rig.all(bannerModern, 0)

	var altered atomic.Bool
	service, err := NewService(Options{Store: rig.store, Catalog: NewCatalog(rig.profiles), Bindings: rig.grant.lookup,
		VerifyProgram: func(path string) error {
			if altered.Load() && strings.HasPrefix(filepath.Base(path), "qbsp") {
				return errors.New("qbsp is not the file its release installed")
			}
			return nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close() })

	facts, err := service.CheckCompatibility(rig.id, true)
	if err != nil || facts["qbsp"].State != binding.FactCompatible {
		t.Fatalf("before: %+v, %v", facts["qbsp"], err)
	}
	asked := rig.probes("qbsp")

	altered.Store(true)
	// The recorded "compatible" is not believed now.
	facts, err = service.CheckCompatibility(rig.id, false)
	if err != nil || facts["qbsp"].State == binding.FactCompatible || !strings.Contains(facts["qbsp"].Detail, "not the file") {
		t.Fatalf("checked: %+v, %v", facts["qbsp"], err)
	}
	if err := service.Compatible(rig.id, "compile"); err == nil || !strings.Contains(err.Error(), "not the file") {
		t.Fatalf("Compatible = %v", err)
	}
	submitted, err := service.Submit(rig.request("compile"))
	if err == nil {
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		finished, waitErr := service.Wait(ctx, submitted.ID)
		if waitErr != nil {
			t.Fatal(waitErr)
		}
		if finished.State != Failed || !strings.Contains(finished.Error, "not the file") {
			t.Fatalf("job: %s %q", finished.State, finished.Error)
		}
	} else if !strings.Contains(err.Error(), "not the file") {
		t.Fatal(err)
	}
	if rig.probes("qbsp") != asked || rig.compiles("qbsp") != 0 {
		t.Fatalf("the refused qbsp was started: %v", rig.invocations())
	}
}
