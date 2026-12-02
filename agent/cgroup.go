package agent

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/cruciblehq/utils-go/crex"
)

// Mount point of the unified cgroup hierarchy on the instance.
const cgroupRoot = "/sys/fs/cgroup"

// Removes the cgroup directory dir and every cgroup below it.
//
// Each directory is removed from the bottom up, since a cgroup directory goes
// away with its interface files but not with child cgroups. A missing
// directory is not an error. A cgroup that still has processes cannot be
// removed.
func removeCgroup(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return crex.Wrap(ErrBlueprint, err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if err := removeCgroup(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return crex.Wrapf(ErrBlueprint, err, "cgroup %q cannot be removed", dir)
	}
	return nil
}
