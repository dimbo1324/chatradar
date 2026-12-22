package api

import (
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/dimbo1324/chatradar/backend/internal/chats"
	"github.com/dimbo1324/chatradar/backend/internal/web"
)

var language = regexp.MustCompile(`^(?:[a-z]{2})?$`)

func checkLanguage(lang string) error {
	if language.MatchString(lang) {
		return nil
	}
	return web.BadRequest("lang_hint: две буквы, например ru, или пусто")
}

func (s *Server) listChats(r *http.Request) (any, error) {
	return chats.List(r.Context(), s.db)
}

func (s *Server) addChat(r *http.Request, p params) (any, error) {
	body, err := web.Read[chats.New](r)
	if err != nil {
		return nil, err
	}
	p["local_only"] = body.LocalOnly
	if _, err := chats.Normalize(body.Ref); err != nil {
		return nil, web.BadRequest(err.Error())
	}
	if err := checkLanguage(body.LangHint); err != nil {
		return nil, err
	}
	chat, err := chats.Add(r.Context(), s.db, body)
	if err != nil {
		return nil, err
	}
	p["id"] = chat.ID
	s.reload(r.Context())
	return chat, nil
}

func (s *Server) updateChat(r *http.Request, p params) (any, error) {
	id, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	p["id"] = id
	body, err := web.Read[chats.Patch](r)
	if err != nil {
		return nil, err
	}
	if body.Enabled != nil {
		p["enabled"] = *body.Enabled
	}
	if body.LocalOnly != nil {
		p["local_only"] = *body.LocalOnly
	}
	p["tags"], p["lang_hint"] = body.Tags != nil, body.LangHint != nil // Only that they were changed.
	if body.LangHint != nil {
		if err := checkLanguage(*body.LangHint); err != nil {
			return nil, err
		}
	}
	chat, err := chats.Update(r.Context(), s.db, id, body)
	if err != nil {
		return nil, err
	}
	s.reload(r.Context())
	return chat, nil
}

func (s *Server) removeChat(r *http.Request, p params) (any, error) {
	id, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	body, err := web.Read[struct {
		Confirm bool `json:"confirm"`
		Purge   bool `json:"purge"`
	}](r)
	if err != nil {
		return nil, err
	}
	p["id"], p["purge"] = id, body.Purge
	if err := web.Confirm(body.Confirm); err != nil {
		return nil, err
	}
	ctx := r.Context()
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return chats.Remove(ctx, tx, id, body.Purge) })
	if err != nil {
		return nil, err
	}
	s.reload(ctx)
	return web.OK, nil
}

func (s *Server) recheckChat(r *http.Request, p params) (any, error) {
	id, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	body, err := web.Read[struct {
		Days int `json:"days"`
	}](r)
	if err != nil {
		return nil, err
	}
	p["id"], p["days"] = id, body.Days
	if body.Days < 0 || body.Days > 3650 {
		return nil, web.BadRequest("days: от 1 до 3650")
	}
	chat, err := chats.Get(r.Context(), s.db, id)
	if err != nil {
		return nil, err
	}
	if chat.ChatID == nil {
		return nil, web.Conflict("коллектор ещё не нашёл этот чат в Telegram")
	}
	// Without the days the collector takes its own default.
	args := map[string]int64{"chat_id": *chat.ChatID, "days": int64(body.Days)}
	_, err = s.command(r.Context(), "recheck", args, quick)
	return web.OK, err
}

// cleanTags writes the tags the way they are kept with the chats.
func cleanTags(in []string) []string {
	out := []string{}
	for _, tag := range in {
		if tag = strings.ToLower(strings.Trim(tag, " #")); tag != "" && !slices.Contains(out, tag) {
			out = append(out, tag)
		}
	}
	return out
}
