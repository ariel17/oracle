package core

import "testing"

func TestNewStatus(t *testing.T) {
	tests := []struct {
		name    string
		version string
		want    Status
	}{
		{name: "dev version", version: "0.1.0-dev", want: Status{Version: "0.1.0-dev", Ready: true}},
		{name: "empty version", version: "", want: Status{Version: "", Ready: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NewStatus(tt.version); got != tt.want {
				t.Errorf("NewStatus(%q) = %+v, want %+v", tt.version, got, tt.want)
			}
		})
	}
}
