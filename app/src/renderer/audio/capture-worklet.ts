// AudioWorklet that hands microphone samples to the page. It runs on the
// audio thread, so it only copies; resampling and VAD happen in capture.ts.

declare const sampleRate: number;
declare function registerProcessor(name: string, ctor: unknown): void;
declare class AudioWorkletProcessor {
  readonly port: MessagePort;
}

class CaptureProcessor extends AudioWorkletProcessor {
  process(inputs: Float32Array[][]): boolean {
    const channel = inputs[0]?.[0];
    if (channel && channel.length > 0) {
      const copy = channel.slice();
      this.port.postMessage({ samples: copy, sampleRate }, [copy.buffer]);
    }
    return true;
  }
}

registerProcessor("oracle-capture", CaptureProcessor);
