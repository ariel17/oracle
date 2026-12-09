# 0001: MVP target operating systems

- Status: accepted
- Date: 2026-12-09
- Issue: #3
- Requirements: NFR-08

## Context

The inception planned a single operating system for the MVP, with the rest in phase 2. The choice affects audio capture and echo cancellation, whisper.cpp acceleration, keychain access, packaging, and CI.

## Decision

The MVP targets **macOS and Linux**. Windows moves to phase 2 (#38).

## Consequences

- CI runs lint, unit, integration, and end-to-end tests on `macos-latest` and `ubuntu-latest` for every PR.
- whisper.cpp (#21) must build with Metal on macOS and with CPU (CUDA optional) on Linux.
- GitHub token storage (#9) needs two keychain backends: macOS Keychain and the Secret Service API (libsecret) on Linux.
- The local TTS engine (#22) must run on both, with per-word timestamps on both.
- Audio capture (#20) is tested on both: Chromium's echo cancellation behaves differently on CoreAudio and PulseAudio/PipeWire.
- Packaging for the MVP: a macOS app bundle and a Linux AppImage or `.deb`; signed Windows installers wait for phase 2.
