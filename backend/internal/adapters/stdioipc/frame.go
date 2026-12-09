package stdioipc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Frame kinds. See docs/ipc.md.
const (
	KindJSON  byte = 0x01
	KindAudio byte = 0x02
)

// ProtocolVersion is announced in the ready message; both sides must match.
const ProtocolVersion = 1

// MaxFrameSize bounds a frame's payload. 1 MiB holds ~32 s of 16 kHz mono
// PCM, far more than any single audio frame.
const MaxFrameSize = 1 << 20

const headerSize = 5 // kind (1) + payload length (4, big-endian)

// ErrFrameTooLarge is returned for a frame over MaxFrameSize.
var ErrFrameTooLarge = errors.New("frame too large")

// Frame is one message on the wire.
type Frame struct {
	Kind    byte
	Payload []byte
}

// WriteFrame writes one frame in a single Write call, so frames written by
// one goroutine at a time are never interleaved.
func WriteFrame(w io.Writer, f Frame) error {
	if len(f.Payload) > MaxFrameSize {
		return fmt.Errorf("write frame: %w (%d bytes)", ErrFrameTooLarge, len(f.Payload))
	}
	buf := make([]byte, headerSize+len(f.Payload))
	buf[0] = f.Kind
	binary.BigEndian.PutUint32(buf[1:headerSize], uint32(len(f.Payload)))
	copy(buf[headerSize:], f.Payload)
	if _, err := w.Write(buf); err != nil {
		return fmt.Errorf("write frame: %w", err)
	}
	return nil
}

// ReadFrame reads one frame. It returns io.EOF only on a clean end of stream
// between frames; a stream cut mid-frame returns io.ErrUnexpectedEOF.
func ReadFrame(r io.Reader) (Frame, error) {
	var hdr [headerSize]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		if errors.Is(err, io.EOF) {
			return Frame{}, io.EOF
		}
		return Frame{}, fmt.Errorf("read frame header: %w", err)
	}
	n := binary.BigEndian.Uint32(hdr[1:])
	if n > MaxFrameSize {
		return Frame{}, fmt.Errorf("read frame: %w (%d bytes)", ErrFrameTooLarge, n)
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return Frame{}, fmt.Errorf("read frame payload: %w", err)
	}
	return Frame{Kind: hdr[0], Payload: payload}, nil
}

// AudioHeaderSize is the size of the header at the start of an audio frame.
const AudioHeaderSize = 12

// AudioFrame is mono 16-bit little-endian PCM with a stream id and a
// per-stream sequence number, so gaps can be detected.
type AudioFrame struct {
	Stream     uint32
	Seq        uint32
	SampleRate uint32
	PCM        []byte // int16 little-endian samples
}

// EncodeAudio builds the payload of a KindAudio frame.
func EncodeAudio(a AudioFrame) []byte {
	buf := make([]byte, AudioHeaderSize+len(a.PCM))
	binary.BigEndian.PutUint32(buf[0:4], a.Stream)
	binary.BigEndian.PutUint32(buf[4:8], a.Seq)
	binary.BigEndian.PutUint32(buf[8:12], a.SampleRate)
	copy(buf[AudioHeaderSize:], a.PCM)
	return buf
}

// DecodeAudio parses the payload of a KindAudio frame.
func DecodeAudio(p []byte) (AudioFrame, error) {
	if len(p) < AudioHeaderSize {
		return AudioFrame{}, fmt.Errorf("audio frame: %d bytes, shorter than its header", len(p))
	}
	if (len(p)-AudioHeaderSize)%2 != 0 {
		return AudioFrame{}, fmt.Errorf("audio frame: odd PCM length %d", len(p)-AudioHeaderSize)
	}
	return AudioFrame{
		Stream:     binary.BigEndian.Uint32(p[0:4]),
		Seq:        binary.BigEndian.Uint32(p[4:8]),
		SampleRate: binary.BigEndian.Uint32(p[8:12]),
		PCM:        p[AudioHeaderSize:],
	}, nil
}
