package main

import (
	"os"
	"testing"
)

func TestGeneratedTypesAreCurrent(t *testing.T) {
	for target, spec := range outputs {
		t.Run(target, func(t *testing.T) {
			data, err := os.ReadFile(spec.file)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != spec.render() {
				t.Fatalf("%s is stale: run go -C src/backend generate ./internal/flow ./internal/model", spec.file)
			}
		})
	}
}
