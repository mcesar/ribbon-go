package ui

import (
	"os"
	"testing"

	"ribbon/internal/rexpane"
)

// TestMain keeps tests from pasting into a real Claude pane when they run inside Rex.
func TestMain(m *testing.M) {
	_ = os.Setenv(rexpane.OffEnv, "off")
	os.Exit(m.Run())
}
