# TTS benchmark (#22)

Measures time to first audio and real-time factor of local Spanish TTS candidates through sherpa-onnx, one sentence per call, as the walkthrough uses them. See [decision 0005](../../docs/decisions/0005-tts.md).

```sh
python3 -m venv .venv && . .venv/bin/activate
pip install "sherpa-onnx<2" numpy   # 2.x rejects Piper models without a lexicon
./fetch-models.sh ~/.cache/oracle-tts
python3 bench.py ~/.cache/oracle-tts --threads 4 --wav /tmp/tts-samples
```

Run it on the machine you'll use Oracle on: `es_AR-daniela-high` becomes the default voice if its first-audio p50 is under 300 ms there.
