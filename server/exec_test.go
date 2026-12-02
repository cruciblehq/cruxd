package server

import (
	"net/http"
	"testing"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/utils-go/httpx"
)

func TestExecContainer(t *testing.T) {
	a := &fakeAgent{}

	w := serveMessage(t, newServer(t, a), http.MethodPost, agent.ContainerExecPath("c1"), agent.MediaTypeExecRequest, agent.ExecRequest{Command: "make"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if ct := w.Header().Get(httpx.HeaderContentType); ct != agent.MediaTypeExecResponse.String() {
		t.Errorf("Content-Type = %q, want %q", ct, agent.MediaTypeExecResponse)
	}
	if a.command != "make" {
		t.Errorf("command = %q, want %q", a.command, "make")
	}

	stream := agent.NewExecReader(w.Body)
	msg, err := stream.Next()
	if err != nil {
		t.Fatalf("first message: %v", err)
	}
	if msg.Type != agent.ExecOutput || msg.Channel != agent.ChannelStdout || string(msg.Data) != "out" {
		t.Errorf("first message = %+v, want output %q on %q", msg, "out", agent.ChannelStdout)
	}
	msg, err = stream.Next()
	if err != nil {
		t.Fatalf("second message: %v", err)
	}
	if msg.Type != agent.ExecOutput || msg.Channel != agent.ChannelStderr || string(msg.Data) != "err" {
		t.Errorf("second message = %+v, want output %q on %q", msg, "err", agent.ChannelStderr)
	}
	msg, err = stream.Next()
	if err != nil {
		t.Fatalf("third message: %v", err)
	}
	if msg.Type != agent.ExecExit || msg.Code != 3 {
		t.Errorf("third message = %+v, want exit with code 3", msg)
	}
}

func TestExecContainerNotStarted(t *testing.T) {
	w := serveMessage(t, newServer(t, &fakeAgent{err: agent.ErrContainerNotStarted}), http.MethodPost, agent.ContainerExecPath("c1"), agent.MediaTypeExecRequest, agent.ExecRequest{Command: "make"})

	msg, err := agent.NewExecReader(w.Body).Next()
	if err != nil {
		t.Fatalf("next: %v", err)
	}
	if msg.Type != agent.ExecError {
		t.Fatalf("Type = %q, want %q", msg.Type, agent.ExecError)
	}
	if msg.Error.Code != agent.ErrorCodeContainerNotStarted {
		t.Errorf("code = %q, want %q", msg.Error.Code, agent.ErrorCodeContainerNotStarted)
	}
}

func TestExecContainerBadRequest(t *testing.T) {
	w := serve(newServer(t, &fakeAgent{}), http.MethodPost, agent.ContainerExecPath("c1"), agent.MediaTypeExecRequest.With(agent.BodyFormat), []byte("{bad"))
	checkError(t, w, agent.ErrorCodeBadRequest)
}
