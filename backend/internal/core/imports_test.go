package core

import (
	"go/build"
	"strings"
	"testing"
)

// TestCoreDoesNotImportAdapters enforces the hexagonal rule from CLAUDE.md:
// core may depend on ports, never on adapters.
func TestCoreDoesNotImportAdapters(t *testing.T) {
	pkg, err := build.ImportDir(".", 0)
	if err != nil {
		t.Fatalf("read package: %v", err)
	}
	for _, imp := range append(pkg.Imports, pkg.TestImports...) {
		if strings.Contains(imp, "/internal/adapters") {
			t.Errorf("core imports adapter package %q", imp)
		}
	}
}
