package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
)

var testBlueprintID = manifest.BlueprintID{Name: "acme/shop", Version: "1.2.3"}

func testInfo() agent.BlueprintInfo {
	return agent.BlueprintInfo{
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

func addBlueprint(t *testing.T, c *Client, started bool) *blueprint {
	t.Helper()
	b, err := c.newBlueprint(testBlueprintID, testInfo(), map[string]agent.ImageID{"api": "sha256:def"})
	if err != nil {
		t.Fatal(err)
	}
	b.started = started
	c.blueprints[testBlueprintID] = b
	return b
}

func TestNewBlueprintLayout(t *testing.T) {
	c := testClient(t)
	b, err := c.newBlueprint(testBlueprintID, testInfo(), nil)
	if err != nil {
		t.Fatalf("newBlueprint() = %v", err)
	}
	if b.namespace != "crux.acme.shop.1.2.3" {
		t.Errorf("namespace = %q, want %q", b.namespace, "crux.acme.shop.1.2.3")
	}
	if b.started {
		t.Error("started = true, want false")
	}
	if len(b.replicas) != 1 {
		t.Fatalf("replicas = %d, want 1", len(b.replicas))
	}
	if b.replicas[0].cgroup != "/crux.acme.shop.1.2.3/s1" {
		t.Errorf("cgroup = %q, want %q", b.replicas[0].cgroup, "/crux.acme.shop.1.2.3/s1")
	}
	w := b.replicas[0].workers[0]
	if w.opts.Env["KEY"] != "value" {
		t.Errorf("worker env KEY = %q, want %q", w.opts.Env["KEY"], "value")
	}
	if !w.opts.HostNetwork {
		t.Error("worker HostNetwork = false, want true")
	}
}

func TestNewBlueprintKeepsImages(t *testing.T) {
	c := testClient(t)
	imgs := map[string]agent.ImageID{"api": "sha256:def"}
	b, err := c.newBlueprint(testBlueprintID, testInfo(), imgs)
	if err != nil {
		t.Fatalf("newBlueprint() = %v", err)
	}
	if b.images["api"] != "sha256:def" {
		t.Errorf("images[api] = %q, want %q", b.images["api"], "sha256:def")
	}
	b.images["api"] = "sha256:other"
	if imgs["api"] != "sha256:def" {
		t.Errorf("caller images[api] = %q, want %q", imgs["api"], "sha256:def")
	}
}

func TestNewBlueprintRejectsInvalidID(t *testing.T) {
	c := testClient(t)
	_, err := c.newBlueprint(manifest.BlueprintID{Name: "shop", Version: "1.0.0"}, testInfo(), nil)
	if !errors.Is(err, manifest.ErrInvalidBlueprintID) {
		t.Errorf("newBlueprint() = %v, want %v", err, manifest.ErrInvalidBlueprintID)
	}
}

func TestBlueprintState(t *testing.T) {
	c := testClient(t)
	b := addBlueprint(t, c, true)
	b.replicas[0].workers[0].running = true
	b.replicas[0].workers[0].restarts = 2

	st := b.state(true)
	if st.ID != testBlueprintID {
		t.Errorf("ID = %v, want %v", st.ID, testBlueprintID)
	}
	if !st.Started {
		t.Error("Started = false, want true")
	}
	if len(st.Replicas) != 1 {
		t.Fatalf("replicas = %d, want 1", len(st.Replicas))
	}
	rs := st.Replicas[0]
	if rs.ID != "api-7f3k" || rs.Service != "api" || rs.Slice != "s1" {
		t.Errorf("replica = %+v, want api-7f3k of api in s1", rs)
	}
	if len(rs.Workers) != 1 {
		t.Fatalf("workers = %d, want 1", len(rs.Workers))
	}
	ws := rs.Workers[0]
	if ws.Name != "main" || ws.Image != "sha256:def" || !ws.Running || ws.Restarts != 2 {
		t.Errorf("worker = %+v, want main running sha256:def with 2 restarts", ws)
	}
}

func TestBlueprintRecord(t *testing.T) {
	c := testClient(t)
	b := addBlueprint(t, c, false)
	rec := b.record(true)
	if rec.ID != testBlueprintID {
		t.Errorf("ID = %v, want %v", rec.ID, testBlueprintID)
	}
	if !rec.Started {
		t.Error("Started = false, want true")
	}
	if rec.Images["api"] != "sha256:def" {
		t.Errorf("Images[api] = %q, want %q", rec.Images["api"], "sha256:def")
	}
}

func TestBlueprintNotFound(t *testing.T) {
	c := testClient(t)
	if _, err := c.blueprint(testBlueprintID); !errors.Is(err, agent.ErrBlueprintNotFound) {
		t.Errorf("blueprint() = %v, want %v", err, agent.ErrBlueprintNotFound)
	}
}

func TestCreateBlueprintRejectsInvalidInfo(t *testing.T) {
	c := testClient(t)
	info := testInfo()
	info.Compute = ""
	if err := c.CreateBlueprint(context.Background(), testBlueprintID, info); !errors.Is(err, agent.ErrInvalidBlueprintInfo) {
		t.Errorf("CreateBlueprint() = %v, want %v", err, agent.ErrInvalidBlueprintInfo)
	}
}

func TestCreateBlueprintExists(t *testing.T) {
	c := testClient(t)
	addBlueprint(t, c, false)
	if err := c.CreateBlueprint(context.Background(), testBlueprintID, testInfo()); !errors.Is(err, agent.ErrBlueprintExists) {
		t.Errorf("CreateBlueprint() = %v, want %v", err, agent.ErrBlueprintExists)
	}
}

func TestCreateBlueprintClosed(t *testing.T) {
	c := testClient(t)
	c.closed.Store(true)
	if err := c.CreateBlueprint(context.Background(), testBlueprintID, testInfo()); !errors.Is(err, agent.ErrClosed) {
		t.Errorf("CreateBlueprint() = %v, want %v", err, agent.ErrClosed)
	}
}

func TestStartBlueprintStarted(t *testing.T) {
	c := testClient(t)
	addBlueprint(t, c, true)
	if err := c.StartBlueprint(context.Background(), testBlueprintID); !errors.Is(err, agent.ErrBlueprintStarted) {
		t.Errorf("StartBlueprint() = %v, want %v", err, agent.ErrBlueprintStarted)
	}
}

func TestStartBlueprintNotFound(t *testing.T) {
	c := testClient(t)
	if err := c.StartBlueprint(context.Background(), testBlueprintID); !errors.Is(err, agent.ErrBlueprintNotFound) {
		t.Errorf("StartBlueprint() = %v, want %v", err, agent.ErrBlueprintNotFound)
	}
}

func TestStopBlueprintNotStarted(t *testing.T) {
	c := testClient(t)
	addBlueprint(t, c, false)
	if err := c.StopBlueprint(context.Background(), testBlueprintID); !errors.Is(err, agent.ErrBlueprintNotStarted) {
		t.Errorf("StopBlueprint() = %v, want %v", err, agent.ErrBlueprintNotStarted)
	}
}

func TestStopBlueprintNotFound(t *testing.T) {
	c := testClient(t)
	if err := c.StopBlueprint(context.Background(), testBlueprintID); !errors.Is(err, agent.ErrBlueprintNotFound) {
		t.Errorf("StopBlueprint() = %v, want %v", err, agent.ErrBlueprintNotFound)
	}
}

func TestReadBlueprint(t *testing.T) {
	c := testClient(t)
	addBlueprint(t, c, true)
	got, err := c.ReadBlueprint(context.Background(), testBlueprintID)
	if err != nil {
		t.Fatalf("ReadBlueprint() = %v", err)
	}
	if got.ID != testBlueprintID {
		t.Errorf("ID = %v, want %v", got.ID, testBlueprintID)
	}
	if !got.Started {
		t.Error("Started = false, want true")
	}
}

func TestReadBlueprintNotFound(t *testing.T) {
	c := testClient(t)
	if _, err := c.ReadBlueprint(context.Background(), testBlueprintID); !errors.Is(err, agent.ErrBlueprintNotFound) {
		t.Errorf("ReadBlueprint() = %v, want %v", err, agent.ErrBlueprintNotFound)
	}
}

func TestListBlueprintsOrdered(t *testing.T) {
	c := testClient(t)
	c.blueprints[manifest.BlueprintID{Name: "acme/shop", Version: "1.10.0"}] = &blueprint{}
	c.blueprints[manifest.BlueprintID{Name: "acme/blog", Version: "1.0.0"}] = &blueprint{}
	c.blueprints[manifest.BlueprintID{Name: "acme/shop", Version: "1.2.0"}] = &blueprint{}
	got, err := c.ListBlueprints(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []manifest.BlueprintID{{Name: "acme/blog", Version: "1.0.0"}, {Name: "acme/shop", Version: "1.2.0"}, {Name: "acme/shop", Version: "1.10.0"}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("ListBlueprints() = %v, want %v", got, want)
	}
}

func TestRemoveBlueprintStarted(t *testing.T) {
	c := testClient(t)
	addBlueprint(t, c, true)
	if err := c.RemoveBlueprint(context.Background(), testBlueprintID); !errors.Is(err, agent.ErrBlueprintStarted) {
		t.Errorf("RemoveBlueprint() = %v, want %v", err, agent.ErrBlueprintStarted)
	}
	if _, err := c.blueprint(testBlueprintID); err != nil {
		t.Errorf("blueprint() after a refused removal = %v, want nil", err)
	}
}

func TestRemoveBlueprintNotFound(t *testing.T) {
	c := testClient(t)
	if err := c.RemoveBlueprint(context.Background(), testBlueprintID); !errors.Is(err, agent.ErrBlueprintNotFound) {
		t.Errorf("RemoveBlueprint() = %v, want %v", err, agent.ErrBlueprintNotFound)
	}
}
