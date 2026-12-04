package agent

import (
	"testing"
	"time"

	"github.com/cruciblehq/spec/agent"
	"github.com/cruciblehq/spec/manifest"
	"github.com/cruciblehq/spec/registry/cache"
)

func TestUnusedEntries(t *testing.T) {
	c := testClient(t)
	named := "sha256:" + "a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90"
	c.blueprints[testBlueprintID] = &blueprint{info: agent.BlueprintInfo{
		Services: []manifest.Ref{{ID: "api", Ref: "acme/api 1.0.0 " + named}},
	}}
	now := time.Now()
	old := now.Add(-2 * cacheMinAge).Unix()
	entries := []*cache.Entry{
		{Digest: "sha256:newer", UsedAt: old + 1},
		{Digest: named, UsedAt: old},
		{Digest: "sha256:recent", UsedAt: now.Unix()},
		{Digest: "sha256:older", UsedAt: old - 1},
	}

	got := c.unusedEntries(entries, now)

	if len(got) != 2 || got[0].Digest != "sha256:older" || got[1].Digest != "sha256:newer" {
		t.Errorf("unusedEntries() = %v, want sha256:older then sha256:newer", digests(got))
	}
}

func digests(entries []*cache.Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Digest
	}
	return out
}
