package ports

import (
	"go/build"
	"strings"
	"testing"
)

// TestPortsDependOnlyOnDomain keeps ports a pure contract: standard library
// and domain only, never adapters or provider SDKs.
func TestPortsDependOnlyOnDomain(t *testing.T) {
	pkg, err := build.ImportDir(".", 0)
	if err != nil {
		t.Fatalf("read package: %v", err)
	}
	for _, imp := range pkg.Imports {
		if strings.Contains(imp, ".") && imp != "github.com/ariel17/oracle/backend/internal/domain" {
			t.Errorf("ports imports %q; only the standard library and domain are allowed", imp)
		}
	}
}
