package main

import (
	"bytes"
	"os"
	"testing"
)

// docs/env-vars.md is generated; it must match what the generator writes now.
func TestEnvVarsDocIsCurrent(t *testing.T) {
	want, err := os.ReadFile("../../docs/env-vars.md")
	if err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	write(&got)
	if !bytes.Equal(got.Bytes(), want) {
		t.Fatal("docs/env-vars.md is stale: run just env-docs")
	}
}
