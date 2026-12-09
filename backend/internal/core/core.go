// Package core holds Oracle's domain model and the session orchestrator.
//
// core depends only on package ports; it never imports adapters or provider
// SDKs. The domain types and the orchestrator arrive with issues #7 and #24.
package core

// Status is the backend's health as reported to the app.
type Status struct {
	Version string
	Ready   bool
}

// NewStatus returns the status of a backend that finished starting up.
func NewStatus(version string) Status {
	return Status{Version: version, Ready: true}
}
