package main

import (
	"encoding/json"
	"os"
	"testing"
)

const (
	asMainEnv = "MULTIROOT_TEST_AS_MAIN"
	argvEnv   = "MULTIROOT_TEST_ARGV_FILE"
)

// The hook foreground re-executes os.Executable(), which is the test binary
// here; with asMainEnv set the binary behaves as the multiroot command.
func TestMain(m *testing.M) {
	if os.Getenv(asMainEnv) == "1" {
		recordWorkerArgv()
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// recordWorkerArgv lets a test see the exact argv words the hook foreground
// gave its worker, which a shell-less exec otherwise leaves unobservable.
func recordWorkerArgv() {
	path := os.Getenv(argvEnv)
	if path == "" || len(os.Args) < 3 || os.Args[1] != "hook" || os.Args[2] != "worker" {
		return
	}
	b, err := json.Marshal(os.Args[3:])
	if err != nil {
		return
	}
	_ = os.WriteFile(path, b, 0o600)
}
