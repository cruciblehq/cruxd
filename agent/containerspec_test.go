package agent

import (
	"errors"
	"slices"
	"testing"

	"github.com/opencontainers/runtime-spec/specs-go"

	"github.com/cruciblehq/spec/agent"
)

func TestApplyProcessOptions(t *testing.T) {
	proc := &specs.Process{Env: []string{"A=base", "B=base"}, Cwd: "/"}
	opts := &agent.ExecOptions{Env: map[string]string{"B": "set", "C": "set"}, Workdir: "/app", User: "1000:2000"}
	if err := applyProcessOptions(proc, opts); err != nil {
		t.Fatalf("applyProcessOptions() = %v", err)
	}
	want := []string{"A=base", "B=set", "C=set"}
	if !slices.Equal(proc.Env, want) {
		t.Errorf("Env = %v, want %v", proc.Env, want)
	}
	if proc.Cwd != "/app" {
		t.Errorf("Cwd = %q, want %q", proc.Cwd, "/app")
	}
	if proc.User.UID != 1000 || proc.User.GID != 2000 {
		t.Errorf("User = %d:%d, want 1000:2000", proc.User.UID, proc.User.GID)
	}
}

func TestApplyProcessOptionsEmpty(t *testing.T) {
	proc := &specs.Process{Env: []string{"A=base"}, Cwd: "/", User: specs.User{UID: 5, GID: 6}}
	if err := applyProcessOptions(proc, &agent.ExecOptions{}); err != nil {
		t.Fatalf("applyProcessOptions() = %v", err)
	}
	if !slices.Equal(proc.Env, []string{"A=base"}) || proc.Cwd != "/" || proc.User.UID != 5 || proc.User.GID != 6 {
		t.Errorf("process = %+v, want it unchanged", proc)
	}
}

func TestApplyProcessOptionsRejectsBadUser(t *testing.T) {
	proc := &specs.Process{}
	if err := applyProcessOptions(proc, &agent.ExecOptions{User: "root"}); !errors.Is(err, ErrInvalidUserID) {
		t.Errorf("applyProcessOptions() = %v, want %v", err, ErrInvalidUserID)
	}
}

func TestParseUserSpecRejectsLargeID(t *testing.T) {
	if _, _, err := parseUserSpec("2147483648"); !errors.Is(err, ErrInvalidUserID) {
		t.Errorf("parseUserSpec() = %v, want %v", err, ErrInvalidUserID)
	}
}

func TestBuildExecProcess(t *testing.T) {
	base := &specs.Spec{Process: &specs.Process{Terminal: true, Args: []string{"serve"}}}
	proc, err := buildExecProcess(base, "echo hi", &agent.ExecOptions{Shell: "/bin/bash"})
	if err != nil {
		t.Fatalf("buildExecProcess() = %v", err)
	}
	want := []string{"/bin/bash", "-c", "echo hi"}
	if !slices.Equal(proc.Args, want) {
		t.Errorf("Args = %v, want %v", proc.Args, want)
	}
	if proc.Terminal {
		t.Error("Terminal = true, want false")
	}
	if base.Process.Args[0] != "serve" {
		t.Errorf("base Args[0] = %q, want %q", base.Process.Args[0], "serve")
	}
}
