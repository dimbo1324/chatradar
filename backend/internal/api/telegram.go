package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/web"
)

const (
	quick = 10 * time.Second
	// The collector asks Telegram and waits for its answer.
	slow = 90 * time.Second
)

// command asks the collector to do something and returns its data. The arguments may be secret: they never get into
// an error.
func (s *Server) command(ctx context.Context, name string, args any, timeout time.Duration) (json.RawMessage, error) {
	var reply event.CommandReply
	if err := s.request(ctx, event.CollectorPrefix+name, args, &reply, timeout); err != nil {
		s.log.Warn("collector did not answer", "command", name)
		return nil, web.Unavailable("коллектор не отвечает")
	}
	if reply.OK {
		return reply.Data, nil
	}
	switch reply.Error {
	case "signed_out":
		return nil, web.Conflict("коллектор не вошёл в аккаунт Telegram")
	case "not_connected":
		return nil, web.Unavailable("у коллектора нет связи с Telegram")
	case "bad_request":
		return nil, web.BadRequest("коллектор не принял параметры команды")
	}
	return nil, web.Unavailable("коллектор не выполнил команду")
}

// reload tells the collector that the list of chats has changed. Without it the collector sees it within a minute.
func (s *Server) reload(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	var reply event.CommandReply
	if err := s.request(ctx, event.CollectorPrefix+"reload", struct{}{}, &reply, 2*time.Second); err != nil {
		s.log.Debug("collector was not told about the chats", "error", err)
	}
}

func (s *Server) simpleCommand(name string) func(*http.Request, params) (any, error) {
	return func(r *http.Request, _ params) (any, error) {
		_, err := s.command(r.Context(), name, struct{}{}, quick)
		return web.OK, err
	}
}

// loginStep is what the collector says about signing in.
type loginStep struct {
	Step        string `json:"step"`
	Problem     string `json:"problem"`
	WaitSeconds int    `json:"wait_seconds"`
}

func (s *Server) login(r *http.Request, name string, args any) (any, error) {
	data, err := s.command(r.Context(), "login."+name, args, slow)
	if err != nil {
		return nil, err
	}
	var step loginStep
	if json.Unmarshal(data, &step) != nil || step.Step == "" {
		return nil, web.Unavailable("коллектор ответил непонятно")
	}
	return step, nil
}

func (s *Server) loginStart(r *http.Request, _ params) (any, error) {
	body, err := web.Read[struct {
		Phone string `json:"phone"`
	}](r)
	if err != nil {
		return nil, err
	}
	phone := cleanPhone(body.Phone)
	if len(phone) < 8 || len(phone) > 16 {
		return nil, web.BadRequest("phone: нужен номер с кодом страны")
	}
	return s.login(r, "start", map[string]string{"phone": phone})
}

// cleanPhone leaves the digits, with a plus before them.
func cleanPhone(s string) string {
	digits := strings.Map(func(c rune) rune {
		if c >= '0' && c <= '9' {
			return c
		}
		return -1
	}, s)
	return "+" + digits
}

func (s *Server) loginCode(r *http.Request, _ params) (any, error) {
	body, err := web.Read[struct {
		Code string `json:"code"`
	}](r)
	if err != nil {
		return nil, err
	}
	code := cleanCode(body.Code)
	if code == "" || len(code) > 32 {
		return nil, web.BadRequest("code: нужен код из Telegram")
	}
	return s.login(r, "code", map[string]string{"code": code})
}

// cleanCode removes the separators: Telegram cancels a code that is sent in a message as it is.
func cleanCode(s string) string {
	return strings.Map(func(c rune) rune {
		if unicode.IsLetter(c) || unicode.IsDigit(c) {
			return c
		}
		return -1
	}, s)
}

func (s *Server) loginPassword(r *http.Request, _ params) (any, error) {
	// A password sent to the bot would stay in the history of Telegram.
	if web.Actor(r) != "cli" {
		return nil, &web.Error{
			Status: http.StatusForbidden, Code: "forbidden", Message: "пароль вводится только в hdctl telegram login",
		}
	}
	body, err := web.Read[struct {
		Password string `json:"password"`
	}](r)
	if err != nil {
		return nil, err
	}
	if body.Password == "" {
		return nil, web.BadRequest("password: пустой пароль")
	}
	return s.login(r, "password", map[string]string{"password": body.Password})
}

func (s *Server) logout(r *http.Request, _ params) (any, error) {
	body, err := web.Read[struct {
		Confirm bool `json:"confirm"`
	}](r)
	if err != nil {
		return nil, err
	}
	if err := web.Confirm(body.Confirm); err != nil {
		return nil, err
	}
	_, err = s.command(r.Context(), "logout", struct{}{}, slow)
	return web.OK, err
}

type dialog struct {
	ChatID   int64  `json:"chat_id"`
	Title    string `json:"title"`
	Username string `json:"username"`
	Kind     string `json:"kind"`
}

func (s *Server) dialogs(r *http.Request) (any, error) {
	data, err := s.command(r.Context(), "dialogs", struct{}{}, slow)
	if err != nil {
		return nil, err
	}
	list := []dialog{}
	if json.Unmarshal(data, &list) != nil {
		return nil, web.Unavailable("коллектор ответил непонятно")
	}
	return list, nil
}
