// Command gantry works with the declarative image recipes sources/*/build.yaml. Its
// check command validates every recipe and fails when one is broken.
package main

// cspell:ignore gantry

import (
	"context"
	"fmt"

	"github.com/megalomania428/container-images/golang/internal/manifest"
)

// runCheck validates every recipe and reports all the broken ones at once.
func runCheck(_ context.Context, root string) error {
	recipes, err := manifest.LoadAll(root)
	if err != nil {
		return err
	}
	fmt.Printf("gantry: %d recipes are valid\n", len(recipes))
	return nil
}
