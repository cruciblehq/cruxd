package agent

import (
	"bytes"
	"context"
	"errors"
	"testing"

	containerd "github.com/containerd/containerd/v2/client"

	"github.com/cruciblehq/spec/agent"
)

type startedTask struct {
	containerd.Task
}

func addContainer(c *Client, started bool) agent.ContainerID {
	ctr := &container{id: "c1"}
	if started {
		ctr.task = startedTask{}
	}
	c.containers[ctr.id] = ctr
	return ctr.id
}

func TestContainerNotFound(t *testing.T) {
	c := testClient(t)
	if _, err := c.container("missing"); !errors.Is(err, agent.ErrContainerNotFound) {
		t.Errorf("container() = %v, want %v", err, agent.ErrContainerNotFound)
	}
}

func TestCreateContainerClosed(t *testing.T) {
	c := testClient(t)
	c.closed.Store(true)
	if _, err := c.CreateContainer(context.Background(), "sha256:def", agent.ExecOptions{}); !errors.Is(err, agent.ErrClosed) {
		t.Errorf("CreateContainer() = %v, want %v", err, agent.ErrClosed)
	}
}

func TestStartContainerStarted(t *testing.T) {
	c := testClient(t)
	id := addContainer(c, true)
	if err := c.StartContainer(context.Background(), id); !errors.Is(err, agent.ErrContainerStarted) {
		t.Errorf("StartContainer() = %v, want %v", err, agent.ErrContainerStarted)
	}
}

func TestStartContainerNotFound(t *testing.T) {
	c := testClient(t)
	if err := c.StartContainer(context.Background(), "missing"); !errors.Is(err, agent.ErrContainerNotFound) {
		t.Errorf("StartContainer() = %v, want %v", err, agent.ErrContainerNotFound)
	}
}

func TestStopContainerNotStarted(t *testing.T) {
	c := testClient(t)
	id := addContainer(c, false)
	if err := c.StopContainer(context.Background(), id); !errors.Is(err, agent.ErrContainerNotStarted) {
		t.Errorf("StopContainer() = %v, want %v", err, agent.ErrContainerNotStarted)
	}
}

func TestExecContainerNotStarted(t *testing.T) {
	c := testClient(t)
	id := addContainer(c, false)
	var out bytes.Buffer
	if _, err := c.ExecContainer(context.Background(), id, &out, &out, "true", agent.ExecOptions{}); !errors.Is(err, agent.ErrContainerNotStarted) {
		t.Errorf("ExecContainer() = %v, want %v", err, agent.ErrContainerNotStarted)
	}
}

func TestRemoveContainerStarted(t *testing.T) {
	c := testClient(t)
	id := addContainer(c, true)
	if err := c.RemoveContainer(context.Background(), id); !errors.Is(err, agent.ErrContainerStarted) {
		t.Errorf("RemoveContainer() = %v, want %v", err, agent.ErrContainerStarted)
	}
	if _, err := c.container(id); err != nil {
		t.Errorf("container() after a refused removal = %v, want nil", err)
	}
}

func TestRemoveContainerNotFound(t *testing.T) {
	c := testClient(t)
	if err := c.RemoveContainer(context.Background(), "missing"); !errors.Is(err, agent.ErrContainerNotFound) {
		t.Errorf("RemoveContainer() = %v, want %v", err, agent.ErrContainerNotFound)
	}
}

func TestUpdateContainerImageConfig(t *testing.T) {
	c := testClient(t)
	id := addContainer(c, false)
	cfg := agent.ImageConfig{Cmd: []string{"serve"}}
	if err := c.UpdateContainerImageConfig(context.Background(), id, cfg); err != nil {
		t.Fatalf("UpdateContainerImageConfig() = %v", err)
	}
	got, err := c.ReadContainerImageConfig(context.Background(), id)
	if err != nil {
		t.Fatalf("ReadContainerImageConfig() = %v", err)
	}
	if len(got.Cmd) != 1 || got.Cmd[0] != "serve" {
		t.Errorf("Cmd = %v, want %v", got.Cmd, cfg.Cmd)
	}
}
