package session

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/ariel17/oracle/backend/internal/adapters/stdioipc"
	"github.com/ariel17/oracle/backend/internal/domain"
)

// Message types received from the app.
const (
	TypeStart   = "session_start"   // payload {path, mode}
	TypeControl = "session_control" // payload {action}
	TypeMode    = "session_mode"    // payload {mode}
)

type startPayload struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
}

// Register routes the session messages of srv to the manager and returns an
// Emit that sends the manager's messages through srv. Replies are an "ok"
// with the request id, or an error.
func Register(srv *stdioipc.Server, ctx context.Context, newManager func(Emit) *Manager) *Manager {
	emit := func(typ string, payload any) {
		b, err := json.Marshal(payload)
		if err != nil {
			return
		}
		_ = srv.Send(stdioipc.Message{Type: typ, Payload: b})
	}
	m := newManager(emit)
	reply := func(id string, err error) (stdioipc.Message, bool) {
		if err != nil {
			return stdioipc.Message{Type: stdioipc.TypeError, ID: id, Error: err.Error()}, true
		}
		return stdioipc.Message{Type: "ok", ID: id}, true
	}
	srv.On(TypeStart, func(in stdioipc.Message) (stdioipc.Message, bool) {
		var p startPayload
		if err := json.Unmarshal(in.Payload, &p); err != nil || p.Path == "" {
			return reply(in.ID, errors.New("session_start needs a path"))
		}
		return reply(in.ID, m.Start(ctx, p.Path, domain.ReadingMode(p.Mode), ""))
	})
	srv.On(TypeControl, func(in stdioipc.Message) (stdioipc.Message, bool) {
		var p struct {
			Action string `json:"action"`
		}
		if err := json.Unmarshal(in.Payload, &p); err != nil {
			return reply(in.ID, errors.New("session_control needs an action"))
		}
		return reply(in.ID, m.Control(ctx, p.Action))
	})
	srv.On(TypeMode, func(in stdioipc.Message) (stdioipc.Message, bool) {
		var p struct {
			Mode string `json:"mode"`
		}
		if err := json.Unmarshal(in.Payload, &p); err != nil {
			return reply(in.ID, errors.New("session_mode needs a mode"))
		}
		return reply(in.ID, m.SwitchMode(ctx, domain.ReadingMode(p.Mode)))
	})
	return m
}
