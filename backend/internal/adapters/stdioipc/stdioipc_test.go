package stdioipc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/core"
	"github.com/ariel17/oracle/backend/internal/ports"
	"github.com/ariel17/oracle/backend/internal/ports/fakes"
)

func jsonFrame(t *testing.T, v any) Frame {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return Frame{Kind: KindJSON, Payload: b}
}

func TestFrameRoundTrip(t *testing.T) {
	tests := []Frame{
		{Kind: KindJSON, Payload: []byte(`{"type":"ping"}`)},
		{Kind: KindAudio, Payload: EncodeAudio(AudioFrame{Stream: 1, Seq: 2, SampleRate: 16000, PCM: []byte{1, 0, 2, 0}})},
		{Kind: KindJSON, Payload: []byte{}},
	}
	var buf bytes.Buffer
	for _, f := range tests {
		if err := WriteFrame(&buf, f); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range tests {
		got, err := ReadFrame(&buf)
		if err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		if got.Kind != want.Kind || !bytes.Equal(got.Payload, want.Payload) {
			t.Fatalf("frame %d = %+v, want %+v", i, got, want)
		}
	}
	if _, err := ReadFrame(&buf); err != io.EOF {
		t.Fatalf("after last frame: %v, want io.EOF", err)
	}
}

func TestReadFrameErrors(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
		want error
	}{
		{name: "cut in header", in: []byte{KindJSON, 0, 0}, want: io.ErrUnexpectedEOF},
		{name: "cut in payload", in: []byte{KindJSON, 0, 0, 0, 5, 'a', 'b'}, want: io.ErrUnexpectedEOF},
		{name: "too large", in: []byte{KindJSON, 0x7f, 0xff, 0xff, 0xff}, want: ErrFrameTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ReadFrame(bytes.NewReader(tt.in)); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
	if err := WriteFrame(io.Discard, Frame{Kind: KindAudio, Payload: make([]byte, MaxFrameSize+1)}); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversized write err = %v", err)
	}
}

func TestDecodeAudio(t *testing.T) {
	a := AudioFrame{Stream: 7, Seq: 42, SampleRate: 16000, PCM: []byte{1, 2, 3, 4}}
	got, err := DecodeAudio(EncodeAudio(a))
	if err != nil || got.Stream != 7 || got.Seq != 42 || got.SampleRate != 16000 || !bytes.Equal(got.PCM, a.PCM) {
		t.Fatalf("round trip = %+v, %v", got, err)
	}
	if _, err := DecodeAudio([]byte{1, 2, 3}); err == nil {
		t.Fatal("short header should fail")
	}
	if _, err := DecodeAudio(append(make([]byte, AudioHeaderSize), 1)); err == nil {
		t.Fatal("odd PCM length should fail")
	}
}

func TestHandle(t *testing.T) {
	s := NewServer(io.Discard, core.NewStatus("test"), nil)
	tests := []struct {
		name  string
		in    Frame
		want  Message
		reply bool
	}{
		{name: "ping", in: jsonFrame(t, Message{Type: TypePing, ID: "1"}), want: Message{Type: TypePong, ID: "1"}, reply: true},
		{name: "unknown type", in: jsonFrame(t, Message{Type: "dance", ID: "7"}), want: Message{Type: TypeError, ID: "7", Error: `unknown message type "dance"`}, reply: true},
		{name: "invalid json", in: Frame{Kind: KindJSON, Payload: []byte("not json")}, want: Message{Type: TypeError, Error: "invalid json"}, reply: true},
		{name: "unknown kind", in: Frame{Kind: 0x09}, want: Message{Type: TypeError, Error: "unknown frame kind 0x09"}, reply: true},
		{name: "audio has no reply", in: Frame{Kind: KindAudio, Payload: EncodeAudio(AudioFrame{Stream: 1, Seq: 0, SampleRate: 16000, PCM: make([]byte, 640)})}, reply: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reply := s.Handle(tt.in)
			if reply != tt.reply || (reply && (got.Type != tt.want.Type || got.ID != tt.want.ID || got.Error != tt.want.Error)) {
				t.Fatalf("Handle = %+v, %v; want %+v, %v", got, reply, tt.want, tt.reply)
			}
		})
	}
}

func TestAudioStatsCountsGaps(t *testing.T) {
	m := fakes.NewMetrics()
	s := NewServer(io.Discard, core.NewStatus("test"), m)
	defer func() {
		if m.Sum(ports.MetricAudioUtterances) != 2 || m.Sum(ports.MetricAudioGaps) != 2 || len(m.Points(ports.MetricAudioFrame)) != 6 {
			t.Errorf("metrics: utterances %v, gaps %v, frames %d", m.Sum(ports.MetricAudioUtterances), m.Sum(ports.MetricAudioGaps), len(m.Points(ports.MetricAudioFrame)))
		}
		if v := m.Violations(); len(v) > 0 {
			t.Error(v)
		}
	}()
	send := func(stream, seq uint32) {
		s.Handle(Frame{Kind: KindAudio, Payload: EncodeAudio(AudioFrame{Stream: stream, Seq: seq, SampleRate: 16000, PCM: make([]byte, 640)})})
	}
	for _, seq := range []uint32{0, 1, 2, 5, 6} { // 3 and 4 missing
		send(1, seq)
	}
	send(2, 0) // a new stream starts its own sequence
	reply, _ := s.Handle(jsonFrame(t, Message{Type: TypeAudioStats, ID: "s"}))
	var st AudioStats
	if err := json.Unmarshal(reply.Payload, &st); err != nil {
		t.Fatal(err)
	}
	if st.Frames != 6 || st.Samples != 6*320 || st.Gaps != 2 {
		t.Fatalf("stats = %+v, want 6 frames, 1920 samples, 2 gaps", st)
	}
}

func TestServeAnswersUntilEOF(t *testing.T) {
	var in bytes.Buffer
	_ = WriteFrame(&in, jsonFrame(t, Message{Type: TypePing, ID: "a"}))
	_ = WriteFrame(&in, Frame{Kind: KindAudio, Payload: EncodeAudio(AudioFrame{Stream: 1, SampleRate: 16000, PCM: make([]byte, 4)})})
	_ = WriteFrame(&in, jsonFrame(t, Message{Type: TypePing, ID: "b"}))
	var out bytes.Buffer

	if err := Serve(context.Background(), &in, &out, core.NewStatus("test"), nil); err != nil {
		t.Fatalf("Serve: %v", err)
	}

	var got []Message
	for {
		f, err := ReadFrame(&out)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		var m Message
		if err := json.Unmarshal(f.Payload, &m); err != nil {
			t.Fatal(err)
		}
		got = append(got, m)
	}
	if len(got) != 3 || got[0].Type != TypeReady || got[0].Version != "test" || got[0].Protocol != ProtocolVersion ||
		got[1].Type != TypePong || got[1].ID != "a" || got[2].ID != "b" {
		t.Fatalf("replies = %+v", got)
	}
}

func TestServeStopsOnCorruptStream(t *testing.T) {
	in := bytes.NewReader([]byte{KindJSON, 0, 0, 0, 9, 'x'})
	if err := Serve(context.Background(), in, io.Discard, core.NewStatus("t"), nil); err == nil {
		t.Fatal("a stream cut mid-frame should be an error")
	}
}

func TestServeReturnsOnCancel(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, pr, io.Discard, core.NewStatus("test"), nil) }()

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve after cancel: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Serve did not return after context cancellation")
	}
}

func TestBargeInRecordsCutLatency(t *testing.T) {
	m := fakes.NewMetrics()
	s := NewServer(io.Discard, core.NewStatus("test"), m)
	send := func(payload string) (Message, bool) {
		return s.Handle(Frame{Kind: KindJSON, Payload: []byte(`{"type":"barge_in","payload":` + payload + `}`)})
	}
	if _, reply := send(`{"generation":2,"sentence":1,"word":3,"playing":true,"cutMs":12.5}`); reply {
		t.Error("barge_in must not be answered")
	}
	send(`{"playing":false,"cutMs":0}`) // voice while silent: not an NFR-01 sample
	if p := m.Points(ports.MetricBargeInCut); len(p) != 1 || p[0].Value != 0.0125 {
		t.Errorf("cut points = %+v", p)
	}
	if reply, ok := send(`"nope"`); !ok || reply.Type != TypeError {
		t.Errorf("bad payload: %+v", reply)
	}
	if v := m.Violations(); len(v) > 0 {
		t.Error(v)
	}
}

func TestRoutes(t *testing.T) {
	var out bytes.Buffer
	in := bytes.Buffer{}
	for _, m := range []Message{{Type: "hello", ID: "1"}, {Type: "quiet", ID: "2"}, {Type: "nope", ID: "3"}} {
		b, _ := json.Marshal(m)
		_ = WriteFrame(&in, Frame{Kind: KindJSON, Payload: b})
	}
	err := Serve(context.Background(), &in, &out, core.NewStatus("t"), nil, func(s *Server) {
		s.On("hello", func(m Message) (Message, bool) { return Message{Type: "hi", ID: m.ID}, true })
		s.On("quiet", func(Message) (Message, bool) { return Message{}, false })
	})
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for {
		f, err := ReadFrame(&out)
		if err != nil {
			break
		}
		var m Message
		_ = json.Unmarshal(f.Payload, &m)
		types = append(types, m.Type+":"+m.ID)
	}
	if strings.Join(types, ",") != "ready:,hi:1,error:3" {
		t.Errorf("replies = %v", types)
	}
}
