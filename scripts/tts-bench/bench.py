"""TTS spike (#22): time to first audio and real-time factor for local engines.

Runs each candidate through sherpa-onnx (the runtime Oracle would embed from
Go) on Spanish sentences, the way the walkthrough uses TTS: one sentence per
call. Prints a Markdown table.

    pip install sherpa-onnx numpy
    ./fetch-models.sh MODELS_DIR
    python3 bench.py MODELS_DIR [--threads N] [--wav OUT_DIR]
"""

import argparse
import os
import statistics
import time
import wave

import numpy as np
import sherpa_onnx

SENTENCES = [
    # 15 words: the acceptance sentence of #22.
    "Los webhooks se reintentan cinco veces con backoff exponencial antes de pasar a la cola.",
    "Cada entrega se firma con HMAC usando una clave distinta por cliente.",
    "¿Por qué se eligió entregar al menos una vez en lugar de exactamente una vez?",
    "El spec no lo justifica, pero una razón probable es simplificar el consumidor.",
]


def candidates(d):
    def piper(name, onnx):
        root = os.path.join(d, name)
        return sherpa_onnx.OfflineTtsModelConfig(
            vits=sherpa_onnx.OfflineTtsVitsModelConfig(
                model=os.path.join(root, onnx),
                tokens=os.path.join(root, "tokens.txt"),
                data_dir=os.path.join(root, "espeak-ng-data"),
            )
        )

    def kokoro(name):
        root = os.path.join(d, name)
        return sherpa_onnx.OfflineTtsModelConfig(
            kokoro=sherpa_onnx.OfflineTtsKokoroModelConfig(
                model=os.path.join(root, "model.int8.onnx"),
                voices=os.path.join(root, "voices.bin"),
                tokens=os.path.join(root, "tokens.txt"),
                data_dir=os.path.join(root, "espeak-ng-data"),
                lang="es",
            )
        )

    return [
        ("Piper es_AR daniela (high)", piper("vits-piper-es_AR-daniela-high", "es_AR-daniela-high.onnx"), 0),
        ("Piper es_MX claude (high)", piper("vits-piper-es_MX-claude-high", "es_MX-claude-high.onnx"), 0),
        ("Piper es_ES davefx (medium)", piper("vits-piper-es_ES-davefx-medium", "es_ES-davefx-medium.onnx"), 0),
        ("Kokoro v1.0 int8, ef_dora", kokoro("kokoro-int8-multi-lang-v1_0"), 28),
    ]


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("models")
    ap.add_argument("--threads", type=int, default=2)
    ap.add_argument("--runs", type=int, default=5)
    ap.add_argument("--wav", help="write one WAV per candidate here, to listen")
    args = ap.parse_args()

    rows = []
    for name, model, sid in candidates(args.models):
        model.num_threads = args.threads
        t0 = time.perf_counter()
        tts = sherpa_onnx.OfflineTts(sherpa_onnx.OfflineTtsConfig(model=model, max_num_sentences=1))
        load = time.perf_counter() - t0
        tts.generate("Hola.", sid=sid)  # warm-up

        firsts, rtfs = [], []
        for _ in range(args.runs):
            for text in SENTENCES:
                first = []
                start = time.perf_counter()

                def on_chunk(samples, progress, start=start, first=first):
                    if not first:
                        first.append(time.perf_counter() - start)
                    return 1

                audio = tts.generate(text, sid=sid, speed=1.0, callback=on_chunk)
                total = time.perf_counter() - start
                dur = len(audio.samples) / audio.sample_rate
                if text == SENTENCES[0]:
                    firsts.append(first[0] if first else total)
                rtfs.append(total / dur)
        if args.wav:
            os.makedirs(args.wav, exist_ok=True)
            audio = tts.generate(" ".join(SENTENCES), sid=sid)
            pcm = (np.clip(np.array(audio.samples), -1, 1) * 32767).astype("<i2").tobytes()
            with wave.open(os.path.join(args.wav, name.split(",")[0].replace(" ", "_") + ".wav"), "wb") as w:
                w.setnchannels(1)
                w.setsampwidth(2)
                w.setframerate(audio.sample_rate)
                w.writeframes(pcm)
        rows.append((name, load, statistics.median(firsts), max(firsts), statistics.median(rtfs), audio.sample_rate))

    print(f"| Candidate | Load (s) | First audio, 15 words, p50 (ms) | max (ms) | RTF p50 | Rate (Hz) |")
    print("| --- | --- | --- | --- | --- | --- |")
    for name, load, p50, mx, rtf, rate in rows:
        print(f"| {name} | {load:.2f} | {p50 * 1000:.0f} | {mx * 1000:.0f} | {rtf:.3f} | {rate} |")


if __name__ == "__main__":
    main()
