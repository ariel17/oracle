// Package ports declares the interfaces core uses to reach the outside world:
// STT, TTS, LLM, spec sources and storage. Each one gets an adapter under
// internal/adapters and an in-memory fake for tests (issue #7).
package ports
