// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kardianos/service"
)

type fakeManager struct {
	calls   []string
	status  service.Status
	statErr error
	failOn  string
}

func (f *fakeManager) do(name string) error {
	f.calls = append(f.calls, name)
	if f.failOn == name {
		return errors.New(name + " failed")
	}
	return nil
}
func (f *fakeManager) Install() error   { return f.do("install") }
func (f *fakeManager) Uninstall() error { return f.do("uninstall") }
func (f *fakeManager) Start() error     { return f.do("start") }
func (f *fakeManager) Stop() error      { return f.do("stop") }
func (f *fakeManager) Restart() error   { return f.do("restart") }
func (f *fakeManager) Status() (service.Status, error) {
	f.calls = append(f.calls, "status")
	return f.status, f.statErr
}

// useFake swaps in a fake manager and records the spec it was built with.
func useFake(t *testing.T, f *fakeManager) *serviceSpec {
	t.Helper()
	var got serviceSpec
	old := newManager
	newManager = func(spec serviceSpec, exe string) (Manager, error) {
		got = spec
		if exe == "" {
			t.Error("executable must be resolved")
		}
		return f, nil
	}
	t.Cleanup(func() { newManager = old })
	return &got
}

func TestInstallStartsServiceWithAbsoluteConfig(t *testing.T) {
	f := &fakeManager{}
	spec := useFake(t, f)
	h := newHarness(t, map[string]string{"OPENAI_API_KEY": "sk-1", "ANTHROPIC_API_KEY": "sk-ant-1"})
	if code := h.run("setup", "--no-key"); code != 0 {
		t.Fatal(h.err.String())
	}
	if code := h.run("install", "--pass-env", "OPENAI_API_KEY", "--pass-env", "UNSET_VAR"); code != 0 {
		t.Fatalf("install: %s", h.err)
	}
	if !slices.Equal(f.calls, []string{"install", "start"}) {
		t.Errorf("calls = %v", f.calls)
	}
	if !filepath.IsAbs(spec.config) || spec.system || spec.env["OPENAI_API_KEY"] != "sk-1" || len(spec.env) != 1 {
		t.Errorf("spec = %+v", spec)
	}
	// The setup template references both keys; only ANTHROPIC is missing.
	if !strings.Contains(h.out.String(), "--pass-env ANTHROPIC_API_KEY") || strings.Contains(h.out.String(), "--pass-env OPENAI_API_KEY") {
		t.Errorf("env warning:\n%s", h.out)
	}
}

func TestInstallRefusesBrokenConfigAndReportsFailures(t *testing.T) {
	useFake(t, &fakeManager{})
	h := newHarness(t, nil)
	if code := h.run("install", "--provider", "nope"); code != 1 {
		t.Error("broken config must not be installed")
	}
	for _, step := range []string{"install", "start"} {
		useFake(t, &fakeManager{failOn: step})
		if code := h.run("install"); code != 1 || !strings.Contains(h.err.String(), step+" failed") {
			t.Errorf("%s failure: %s", step, h.err)
		}
	}
}

func TestUninstallAndServiceActions(t *testing.T) {
	f := &fakeManager{failOn: "stop"} // stopping an already stopped service is fine
	spec := useFake(t, f)
	h := newHarness(t, nil)
	if code := h.run("uninstall", "--system"); code != 0 || !spec.system || !slices.Equal(f.calls, []string{"stop", "uninstall"}) {
		t.Errorf("uninstall: code=%d calls=%v spec=%+v", code, f.calls, spec)
	}
	f.calls, f.failOn = nil, ""
	for _, a := range []string{"start", "stop", "restart"} {
		if code := h.run("service", a); code != 0 {
			t.Errorf("service %s: %s", a, h.err)
		}
	}
	if !slices.Equal(f.calls, []string{"start", "stop", "restart"}) {
		t.Errorf("calls = %v", f.calls)
	}
	f.failOn = "restart"
	if code := h.run("service", "restart"); code != 1 {
		t.Error("restart failure must surface")
	}
	f.failOn = "uninstall"
	if code := h.run("uninstall"); code != 1 {
		t.Error("uninstall failure must surface")
	}
}

func TestServiceStatus(t *testing.T) {
	cases := []struct {
		st   service.Status
		err  error
		want string
		code int
	}{
		{service.StatusRunning, nil, "running", 0},
		{service.StatusStopped, nil, "stopped", 0},
		{service.StatusUnknown, nil, "unknown", 0},
		{0, service.ErrNotInstalled, "not installed", 0},
		{0, errors.New("boom"), "", 1},
	}
	for _, c := range cases {
		useFake(t, &fakeManager{status: c.st, statErr: c.err})
		h := newHarness(t, nil)
		if code := h.run("service", "status"); code != c.code || !strings.Contains(h.out.String(), c.want) {
			t.Errorf("status %v/%v: code=%d out=%s", c.st, c.err, code, h.out)
		}
	}
}

func TestKardianosConfig(t *testing.T) {
	user := serviceSpec{config: "/etc/pg.yaml", env: map[string]string{"A": "1"}}.kardianos("/bin/promptgate")
	if user.Name != "promptgate" || user.Executable != "/bin/promptgate" ||
		!slices.Equal(user.Arguments, []string{"start", "--config", "/etc/pg.yaml"}) || user.EnvVars["A"] != "1" {
		t.Errorf("config = %+v", user)
	}
	if user.Option["UserService"] != true {
		t.Error("default must be a per-user service")
	}
	if sys := (serviceSpec{system: true}).kardianos("/x"); sys.Option["UserService"] != false {
		t.Error("--system must install system-wide")
	}
}

func TestEnvRefsAndProgram(t *testing.T) {
	got := envRefs("a: ${B}\nb: ${A:-x}\nc: ${B}\nd: ${unterminated")
	if !slices.Equal(got, []string{"A", "B"}) {
		t.Errorf("envRefs = %v", got)
	}
	ran := make(chan struct{})
	p := &program{run: func(ctx context.Context) error { close(ran); <-ctx.Done(); return nil }}
	if err := p.Start(nil); err != nil {
		t.Fatal(err)
	}
	<-ran
	if err := p.Stop(nil); err != nil {
		t.Errorf("stop: %v", err)
	}
	// A run that fails on its own exits instead of leaving a process
	// that serves nothing.
	exited := make(chan error, 1)
	failing := &program{run: func(context.Context) error { return errors.New("bind: address already in use") },
		exit: func(err error) { exited <- err }}
	if err := failing.Start(nil); err != nil {
		t.Fatal(err)
	}
	if err := <-exited; err == nil || !strings.Contains(err.Error(), "already in use") {
		t.Errorf("exit got %v", err)
	}
	if handled, _ := NewApp().runAsService(nil); handled {
		t.Error("tests run interactively; the service runtime must not engage")
	}
	h := newHarness(t, nil)
	h.app.Executable = func() (string, error) { return "", errors.New("no exe") }
	if code := h.run("service", "status"); code != 1 {
		t.Error("unresolvable executable must fail")
	}
}
