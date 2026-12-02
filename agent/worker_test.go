package agent

import (
	"context"
	"testing"
)

func TestDiscardWorkerWithoutContainer(t *testing.T) {
	c := testClient(t)
	w := &worker{running: true}
	if err := c.discardWorker(context.Background(), w); err != nil {
		t.Errorf("discardWorker() = %v, want nil", err)
	}
}
