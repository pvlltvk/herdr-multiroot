package main

import (
	"os"
	"testing"
)

const asMainEnv = "MULTIROOT_TEST_AS_MAIN"

// The hook foreground re-executes os.Executable(), which is the test binary
// here; with asMainEnv set the binary behaves as the multiroot command.
func TestMain(m *testing.M) {
	if os.Getenv(asMainEnv) == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}
