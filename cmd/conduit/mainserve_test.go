package main

import "testing"

// TestRunServeFlagErrors covers the serve subcommand's flag parsing: bad
// flags and stray arguments are rejected before anything binds a socket.
func TestRunServeFlagErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"unknown flag", []string{"-nope"}},
		{"bad port value", []string{"-port", "abc"}},
		{"extra arguments", []string{"-port", "0", "extra"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := runServe(tt.args); err == nil {
				t.Errorf("runServe(%v) = nil, want an error", tt.args)
			}
		})
	}
}
