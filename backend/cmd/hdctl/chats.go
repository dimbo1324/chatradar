package main

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type chat struct {
	ID        int64      `json:"id"`
	Ref       string     `json:"ref"`
	ChatID    *int64     `json:"chat_id"`
	Title     string     `json:"title"`
	Username  string     `json:"username"`
	Kind      string     `json:"kind"`
	Enabled   bool       `json:"enabled"`
	LocalOnly bool       `json:"local_only"`
	LangHint  string     `json:"lang_hint"`
	Tags      []string   `json:"tags"`
	Phase     string     `json:"phase"`
	Problem   string     `json:"problem"`
	Messages  int64      `json:"messages"`
	AddedAt   *time.Time `json:"added_at"`
}

func (ch chat) name() string {
	if ch.Title != "" {
		return cut(ch.Title, 40)
	}
	return cut(ch.Ref, 40)
}

func (ch chat) path() string { return "/v1/chats/" + strconv.FormatInt(ch.ID, 10) }

var phases = map[string]string{
	"recover": "восстановление", "head_backfill": "первая загрузка", "catch_up": "догоняет", "live": "на связи",
	"paused": "пауза", "no_access": "нет доступа", "": "ждёт коллектора",
}

func (c *cli) chatTable(chats []chat) {
	var rows [][]string
	for _, ch := range chats {
		state, ok := phases[ch.Phase]
		if !ok {
			state = line(ch.Phase)
		}
		if !ch.Enabled {
			state = "пауза"
		}
		if ch.Problem != "" {
			state += " (" + line(ch.Problem) + ")"
		}
		rows = append(rows, []string{
			strconv.FormatInt(ch.ID, 10), ch.name(), cut(ch.Ref, 40), state, strconv.FormatInt(ch.Messages, 10),
			yes(ch.LocalOnly), orDash(line(ch.LangHint)), orDash(line(strings.Join(ch.Tags, ", "))),
		})
	}
	c.table([]string{"№", "ЧАТ", "АДРЕС", "СОСТОЯНИЕ", "СООБЩЕНИЙ", "ЛОКАЛЬНО", "ЯЗЫК", "МЕТКИ"}, rows,
		"Чатов нет. Добавьте: hdctl chats add @имя")
}

func (c *cli) loadChats() ([]chat, error) {
	var all []chat
	err := c.get("/v1/chats", &all)
	return all, err
}

// findChat understands the number in the list, the id, @name, a t.me address and the title.
func findChat(all []chat, ref string) (chat, error) {
	ref = strings.TrimSpace(ref)
	name := strings.TrimPrefix(strings.TrimPrefix(ref, "https://"), "http://")
	name = strings.TrimPrefix(strings.TrimPrefix(name, "t.me/"), "@")
	name = strings.TrimSuffix(name, "/")
	var byTitle []chat
	for _, ch := range all {
		switch {
		case ref == strconv.FormatInt(ch.ID, 10),
			ch.ChatID != nil && ref == strconv.FormatInt(*ch.ChatID, 10),
			strings.EqualFold(ref, ch.Ref), strings.EqualFold("@"+name, ch.Ref),
			ch.Username != "" && strings.EqualFold(name, ch.Username):
			return ch, nil
		case strings.EqualFold(ref, ch.Title):
			byTitle = append(byTitle, ch)
		}
	}
	switch len(byTitle) {
	case 1:
		return byTitle[0], nil
	case 0:
		return chat{}, fmt.Errorf("чата %q нет в списке: hdctl chats list", ref)
	}
	return chat{}, fmt.Errorf("чатов с названием %q несколько: укажите номер из hdctl chats list", ref)
}

func (c *cli) chat(ref string) (chat, error) {
	all, err := c.loadChats()
	if err != nil {
		return chat{}, err
	}
	return findChat(all, ref)
}

// chatIDs turns the values of --chat into ids of Telegram.
func (c *cli) chatIDs(refs []string) ([]int64, error) {
	ids := []int64{}
	if len(refs) == 0 {
		return ids, nil
	}
	all, err := c.loadChats()
	if err != nil {
		return nil, err
	}
	for _, ref := range refs {
		ch, err := findChat(all, ref)
		if err != nil {
			return nil, err
		}
		if ch.ChatID == nil {
			return nil, fmt.Errorf("коллектор ещё не нашёл чат %q в Telegram", ref)
		}
		ids = append(ids, *ch.ChatID)
	}
	return ids, nil
}

func listChats(c *cli, _ []string) error {
	all, err := c.loadChats()
	if err != nil {
		return err
	}
	return c.show(func() { c.chatTable(all) })
}

func addChat(c *cli, args []string) error {
	body := map[string]any{"ref": args[0], "local_only": c.localOnly, "tags": split(c.tags), "lang_hint": c.lang}
	var added chat
	if err := c.post("/v1/chats", body, &added); err != nil {
		return err
	}
	return c.show(func() { c.chatTable([]chat{added}) })
}

func removeChat(c *cli, args []string) error {
	ch, err := c.chat(args[0])
	if err != nil {
		return err
	}
	question := fmt.Sprintf("Чат «%s» будет убран из списка, сбор прекратится. Архив и индекс останутся.", ch.name())
	if c.purge {
		question = fmt.Sprintf("Чат «%s» будет убран из списка и из индекса: поиск его больше не найдёт. Архив останется.",
			ch.name())
	}
	if err := c.confirm(question); err != nil {
		return err
	}
	body := map[string]any{"confirm": true, "purge": c.purge}
	// The index of a big chat is not removed at once.
	if err := c.call(c.control, http.MethodDelete, ch.path(), body, nil, longest); err != nil {
		return err
	}
	return c.done("Чат убран.")
}

func (c *cli) patchChat(ch chat, body map[string]any) error {
	var changed chat
	if err := c.call(c.control, http.MethodPatch, ch.path(), body, &changed, usual); err != nil {
		return err
	}
	return c.show(func() { c.chatTable([]chat{changed}) })
}

func setChat(c *cli, args []string) error {
	body, err := assignments(args[1:], map[string]kind{
		"enabled": yesNo, "local_only": yesNo, "tags": words, "lang_hint": word,
	})
	if err != nil {
		return err
	}
	ch, err := c.chat(args[0])
	if err != nil {
		return err
	}
	if ch.LocalOnly && body["local_only"] == false {
		err := c.confirm(fmt.Sprintf("Сообщения чата «%s» сможет читать облачная модель.", ch.name()))
		if err != nil {
			return err
		}
	}
	return c.patchChat(ch, body)
}

func pauseChat(c *cli, args []string) error  { return c.collect(args, false) }
func resumeChat(c *cli, args []string) error { return c.collect(args, true) }

// collect switches the collection of one chat or of all of them.
func (c *cli) collect(args []string, on bool) error {
	if len(args) == 1 {
		ch, err := c.chat(args[0])
		if err != nil {
			return err
		}
		return c.patchChat(ch, map[string]any{"enabled": on})
	}
	path, text := "/v1/collector/pause", "Сбор приостановлен."
	if on {
		path, text = "/v1/collector/resume", "Сбор продолжается."
	}
	if err := c.post(path, nil, nil); err != nil {
		return err
	}
	return c.done(text)
}

func recheckChat(c *cli, args []string) error {
	if c.days < 0 {
		return errors.New("--days: нужно положительное число")
	}
	ch, err := c.chat(args[0])
	if err != nil {
		return err
	}
	if err := c.post(ch.path()+"/recheck", map[string]any{"days": c.days}, nil); err != nil {
		return err
	}
	return c.done("Коллектор проверит правки и удаления.")
}
