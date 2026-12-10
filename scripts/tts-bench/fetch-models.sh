#!/bin/sh
# Downloads the TTS spike candidates (#22) from sherpa-onnx's releases.
set -eu
dir=${1:?usage: fetch-models.sh DIR}
mkdir -p "$dir"
cd "$dir"
for m in vits-piper-es_AR-daniela-high vits-piper-es_MX-claude-high vits-piper-es_ES-davefx-medium kokoro-int8-multi-lang-v1_0; do
  [ -d "$m" ] && continue
  curl -fsSL "https://github.com/k2-fsa/sherpa-onnx/releases/download/tts-models/$m.tar.bz2" | tar xj
done
