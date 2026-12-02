package main

import (
	"errors"
	"testing"

	specagent "github.com/cruciblehq/spec/agent"
)

func TestParseOptionsDefaults(t *testing.T) {
	opts, err := parseOptions(nil)
	if err != nil {
		t.Fatalf("parseOptions() = %v, want nil", err)
	}
	if opts.Port != specagent.DefaultPort {
		t.Errorf("Port = %d, want %d", opts.Port, specagent.DefaultPort)
	}
	if opts.Enrollment != "" {
		t.Errorf("Enrollment = %q, want %q", opts.Enrollment, "")
	}
	if opts.NoLocalResources {
		t.Error("NoLocalResources = true, want false")
	}
}

func TestParseOptions(t *testing.T) {
	opts, err := parseOptions([]string{"--port", "9000", "--enrollment", "/etc/crucible/enrollment.json", "--no-local-resources"})
	if err != nil {
		t.Fatalf("parseOptions() = %v, want nil", err)
	}
	if opts.Port != 9000 {
		t.Errorf("Port = %d, want %d", opts.Port, 9000)
	}
	if opts.Enrollment != "/etc/crucible/enrollment.json" {
		t.Errorf("Enrollment = %q, want %q", opts.Enrollment, "/etc/crucible/enrollment.json")
	}
	if !opts.NoLocalResources {
		t.Error("NoLocalResources = false, want true")
	}
}

func TestParseOptionsPortOutOfRange(t *testing.T) {
	if _, err := parseOptions([]string{"--port", "0"}); !errors.Is(err, ErrInvalidPort) {
		t.Errorf("parseOptions() = %v, want %v", err, ErrInvalidPort)
	}
}

func TestParseOptionsUnknownFlag(t *testing.T) {
	if _, err := parseOptions([]string{"--unknown"}); err == nil {
		t.Error("parseOptions() = nil, want an error")
	}
}
