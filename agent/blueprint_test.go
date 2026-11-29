package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
	"github.com/cruciblehq/utils-go/retry"
)

func testClient(t *testing.T, ctx context.Context) *Client {
	t.Helper()
	restarts, err := retry.NewConstant(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return &Client{
		namespace:    DefaultNamespace,
		blueprintDir: t.TempDir(),
		restarts:     restarts,
		ctx:          ctx,
		blueprints:   make(map[manifest.BlueprintID]*blueprint),
	}
}

func testRequest() agent.ApplyRequest {
	return agent.ApplyRequest{
		Blueprint:    manifest.BlueprintID{Name: "acme/shop", Version: "1.2.3"},
		Compute:      "c1",
		Services:     []manifest.Ref{{ID: "api", Ref: "acme/api 1.0.0 sha256:abc"}},
		Environments: map[string]manifest.Environment{"prod": {ID: "prod", Variables: map[string]string{"KEY": "value"}}},
		Slices: map[string]manifest.Slice{"s1": {
			Compute: "c1",
			Replicas: []manifest.Replica{{
				ID:          "api-7f3k",
				Service:     "api",
				Environment: "prod",
				Workers:     []manifest.Worker{{Name: "main"}},
			}},
		}},
	}
}

func TestBlueprintNamespace(t *testing.T) {
	c := testClient(t, context.Background())
	ns, err := c.blueprintNamespace(manifest.BlueprintID{Name: "acme/shop", Version: "1.2.3"})
	if err != nil {
		t.Fatalf("blueprintNamespace() = %v", err)
	}
	if ns != "crux.acme.shop.1.2.3" {
		t.Errorf("blueprintNamespace() = %q, want %q", ns, "crux.acme.shop.1.2.3")
	}
}

func TestBlueprintNamespacePrerelease(t *testing.T) {
	c := testClient(t, context.Background())
	ns, err := c.blueprintNamespace(manifest.BlueprintID{Name: "acme/api", Version: "1.2.3-rc.1"})
	if err != nil {
		t.Fatalf("blueprintNamespace() = %v", err)
	}
	if ns != "crux.acme.api.1.2.3-rc.1" {
		t.Errorf("blueprintNamespace() = %q, want %q", ns, "crux.acme.api.1.2.3-rc.1")
	}
}

func TestBlueprintNamespaceRejectsInvalidBlueprint(t *testing.T) {
	c := testClient(t, context.Background())
	_, err := c.blueprintNamespace(manifest.BlueprintID{Name: "../escape", Version: "1.0.0"})
	if !errors.Is(err, manifest.ErrInvalidBlueprintID) {
		t.Errorf("blueprintNamespace() = %v, want %v", err, manifest.ErrInvalidBlueprintID)
	}
}

func TestBlueprintNamespaceRejectsLongName(t *testing.T) {
	c := testClient(t, context.Background())
	c.namespace = "a-namespace-long-enough-to-push-the-joined-name-past-the-limit"
	_, err := c.blueprintNamespace(manifest.BlueprintID{Name: "acme/a123456789b123456789c123456789", Version: "1.0.0"})
	if !errors.Is(err, ErrBlueprint) {
		t.Errorf("blueprintNamespace() = %v, want %v", err, ErrBlueprint)
	}
}

func TestNewBlueprintLayout(t *testing.T) {
	c := testClient(t, context.Background())
	b, err := c.newBlueprint(testRequest())
	if err != nil {
		t.Fatalf("newBlueprint() = %v", err)
	}
	if b.namespace != "crux.acme.shop.1.2.3" {
		t.Errorf("namespace = %q, want %q", b.namespace, "crux.acme.shop.1.2.3")
	}
	if len(b.replicas) != 1 || b.replicas[0].cgroup != "/crux.acme.shop.1.2.3/s1" {
		t.Fatalf("replicas = %v, want one in cgroup %q", b.replicas, "/crux.acme.shop.1.2.3/s1")
	}
	w := b.replicas[0].workers[0]
	if w.image != "crucible/service/api" {
		t.Errorf("worker image = %q, want %q", w.image, "crucible/service/api")
	}
	if w.opts.Env["KEY"] != "value" || !w.opts.HostNetwork {
		t.Errorf("worker options = %+v, want the environment and the host network", w.opts)
	}
}

func TestNewBlueprintEndsWithClient(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	c := testClient(t, ctx)
	b, err := c.newBlueprint(testRequest())
	if err != nil {
		t.Fatalf("newBlueprint() = %v", err)
	}
	cancel()
	if b.ctx.Err() == nil {
		t.Error("blueprint context is still active after the client context ended")
	}
}

func TestBlueprintStatus(t *testing.T) {
	c := testClient(t, context.Background())
	b, err := c.newBlueprint(testRequest())
	if err != nil {
		t.Fatalf("newBlueprint() = %v", err)
	}
	b.replicas[0].workers[0].running = true
	b.replicas[0].workers[0].restarts = 2

	st := b.status()
	if st.Blueprint != b.request.Blueprint || len(st.Replicas) != 1 {
		t.Fatalf("status = %+v, want one replica of blueprint %v", st, b.request.Blueprint)
	}
	rs := st.Replicas[0]
	if rs.Service != "api" || rs.Slice != "s1" || len(rs.Workers) != 1 {
		t.Fatalf("replica status = %+v, want one worker of api in s1", rs)
	}
	if ws := rs.Workers[0]; !ws.Running || ws.Restarts != 2 || ws.Image != "crucible/service/api" {
		t.Errorf("worker status = %+v, want running with 2 restarts", ws)
	}
}

func TestApplyRejectsInvalidRequest(t *testing.T) {
	c := testClient(t, context.Background())
	req := testRequest()
	req.Compute = ""
	if err := c.Apply(context.Background(), req); !errors.Is(err, agent.ErrInvalidApply) {
		t.Errorf("Apply() = %v, want %v", err, agent.ErrInvalidApply)
	}
}

func TestApplySameRequestDoesNothing(t *testing.T) {
	c := testClient(t, context.Background())
	b, err := c.newBlueprint(testRequest())
	if err != nil {
		t.Fatal(err)
	}
	c.blueprints[b.request.Blueprint] = b
	req := testRequest()
	req.Token = "token"
	req.TokenRegistry = "https://hub.example.com"
	if err := c.Apply(context.Background(), req); err != nil {
		t.Errorf("Apply() = %v, want nil", err)
	}
}

func TestApplyDifferentRequestFails(t *testing.T) {
	c := testClient(t, context.Background())
	b, err := c.newBlueprint(testRequest())
	if err != nil {
		t.Fatal(err)
	}
	c.blueprints[b.request.Blueprint] = b
	changed := testRequest()
	changed.Environments["prod"] = manifest.Environment{ID: "prod", Variables: map[string]string{"KEY": "other"}}
	if err := c.Apply(context.Background(), changed); !errors.Is(err, agent.ErrBlueprintChanged) {
		t.Errorf("Apply() = %v, want %v", err, agent.ErrBlueprintChanged)
	}
}

func TestInspectBlueprintNotFound(t *testing.T) {
	c := testClient(t, context.Background())
	_, err := c.InspectBlueprint(context.Background(), manifest.BlueprintID{Name: "acme/shop", Version: "1.0.0"})
	if !errors.Is(err, agent.ErrNotFound) {
		t.Errorf("InspectBlueprint() = %v, want %v", err, agent.ErrNotFound)
	}
}

func TestListBlueprintsOrdered(t *testing.T) {
	c := testClient(t, context.Background())
	for _, id := range []manifest.BlueprintID{{Name: "acme/shop", Version: "1.10.0"}, {Name: "acme/blog", Version: "1.0.0"}, {Name: "acme/shop", Version: "1.2.0"}} {
		c.blueprints[id] = &blueprint{}
	}
	got, err := c.ListBlueprints(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []manifest.BlueprintID{{Name: "acme/blog", Version: "1.0.0"}, {Name: "acme/shop", Version: "1.2.0"}, {Name: "acme/shop", Version: "1.10.0"}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("ListBlueprints() = %v, want %v", got, want)
	}
}

func TestSameRequest(t *testing.T) {
	a := testRequest()
	b := testRequest()
	b.Environments = map[string]manifest.Environment{"prod": a.Environments["prod"]}
	same, err := sameRequest(a, b)
	if err != nil || !same {
		t.Errorf("sameRequest() = %v, %v, want true", same, err)
	}
	b.Slices["s1"].Replicas[0].ID = "api-9a2b"
	same, err = sameRequest(a, b)
	if err != nil || same {
		t.Errorf("sameRequest() of different replicas = %v, %v, want false", same, err)
	}
}

func TestSleepEndsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if sleep(ctx, time.Hour) {
		t.Error("sleep() = true, want false after the context ended")
	}
}

func TestSleepElapses(t *testing.T) {
	if !sleep(context.Background(), time.Millisecond) {
		t.Error("sleep() = false, want true")
	}
}

func TestRemoveCgroupRemovesNestedDirectories(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "blueprint")
	if err := os.MkdirAll(filepath.Join(dir, "s1", "worker"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := removeCgroup(dir); err != nil {
		t.Fatalf("removeCgroup() = %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("cgroup directory still exists: %v", err)
	}
}

func TestRemoveCgroupMissing(t *testing.T) {
	if err := removeCgroup(filepath.Join(t.TempDir(), "missing")); err != nil {
		t.Errorf("removeCgroup() = %v, want nil", err)
	}
}
