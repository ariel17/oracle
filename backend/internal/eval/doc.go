// Package eval holds evaluations against real models. Its tests carry the
// live build tag: they need API keys, cost money, and never run in CI.
//
//	ANTHROPIC_API_KEY=... go test -tags live -v ./internal/eval/
package eval
