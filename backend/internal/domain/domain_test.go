package domain

import (
	"go/build"
	"strings"
	"testing"
)

func TestOriginValidAndCitation(t *testing.T) {
	tests := []struct {
		origin       Origin
		valid, needs bool
	}{
		{OriginSpec, true, true},
		{OriginPR, true, true},
		{OriginDeduction, true, false},
		{OriginInference, true, false},
		{Origin("guess"), false, false},
		{Origin(""), false, false},
	}
	for _, tt := range tests {
		t.Run(string(tt.origin), func(t *testing.T) {
			if got := tt.origin.Valid(); got != tt.valid {
				t.Errorf("Valid() = %v, want %v", got, tt.valid)
			}
			if got := tt.origin.NeedsCitation(); got != tt.needs {
				t.Errorf("NeedsCitation() = %v, want %v", got, tt.needs)
			}
		})
	}
}

func TestEnumsValid(t *testing.T) {
	for _, m := range []ReadingMode{ModeExplainOnly, ModeReadAndExplain, ModeSkim, ModeChangesOnly} {
		if !m.Valid() {
			t.Errorf("mode %q should be valid", m)
		}
	}
	if ReadingMode("fast").Valid() {
		t.Error(`mode "fast" should be invalid`)
	}
	for _, s := range []SourceType{SourceFile, SourcePR} {
		if !s.Valid() {
			t.Errorf("source %q should be valid", s)
		}
	}
	if SourceType("ftp").Valid() {
		t.Error(`source "ftp" should be invalid`)
	}
}

func TestExplanationValidate(t *testing.T) {
	base := Explanation{SegmentID: "s1", Level: 0}
	tests := []struct {
		name    string
		mutate  func(e *Explanation)
		wantErr string
	}{
		{name: "valid without reasons", mutate: func(*Explanation) {}},
		{name: "valid spec reason with ref", mutate: func(e *Explanation) {
			e.Reasons = []Reason{{Text: "x", Origin: OriginSpec, Ref: "s2"}}
		}},
		{name: "valid inference without ref", mutate: func(e *Explanation) {
			e.Reasons = []Reason{{Text: "x", Origin: OriginInference}}
		}},
		{name: "missing segment", mutate: func(e *Explanation) { e.SegmentID = "" }, wantErr: "without segment id"},
		{name: "level too deep", mutate: func(e *Explanation) { e.Level = MaxDepth + 1 }, wantErr: "out of range"},
		{name: "negative level", mutate: func(e *Explanation) { e.Level = -1 }, wantErr: "out of range"},
		{name: "unknown origin", mutate: func(e *Explanation) {
			e.Reasons = []Reason{{Text: "x", Origin: "vibes"}}
		}, wantErr: "unknown origin"},
		{name: "spec reason without ref", mutate: func(e *Explanation) {
			e.Reasons = []Reason{{Text: "x", Origin: OriginSpec}}
		}, wantErr: "without a reference"},
		{name: "pr reason without ref", mutate: func(e *Explanation) {
			e.Reasons = []Reason{{Text: "x", Origin: OriginPR}}
		}, wantErr: "without a reference"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := base
			tt.mutate(&e)
			err := e.Validate()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Validate() = %v, want error containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestProjectFullName(t *testing.T) {
	if got := (Project{Owner: "ariel17", Repo: "oracle"}).FullName(); got != "ariel17/oracle" {
		t.Errorf("FullName() = %q", got)
	}
}

// TestDomainImportsOnlyStdlib keeps domain free of internal dependencies,
// so ports and core can both import it without cycles.
func TestDomainImportsOnlyStdlib(t *testing.T) {
	pkg, err := build.ImportDir(".", 0)
	if err != nil {
		t.Fatalf("read package: %v", err)
	}
	for _, imp := range pkg.Imports {
		if strings.Contains(imp, ".") {
			t.Errorf("domain imports non-stdlib package %q", imp)
		}
	}
}
