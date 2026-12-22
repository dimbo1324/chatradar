package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var commands = []command{
	{"status", "", "состояние служб, коллектора и очередей", 0, 0, nil, showStatus},

	{"chats list", "", "список чатов", 0, 0, nil, listChats},
	{"chats add", "<чат>", "добавить чат: @имя, ссылка t.me или id", 1, 1, []string{"local-only", "tags", "lang"}, addChat},
	{"chats remove", "<чат>", "убрать чат из списка", 1, 1, []string{"purge"}, removeChat},
	{"chats set", "<чат> имя=значение…", "изменить enabled, local_only, tags, lang_hint", 2, -1, nil, setChat},
	{"chats pause", "[чат]", "приостановить сбор: чата или весь", 0, 1, nil, pauseChat},
	{"chats resume", "[чат]", "продолжить сбор: чата или весь", 0, 1, nil, resumeChat},
	{"chats recheck", "<чат>", "проверить правки и удаления за последние дни", 1, 1, []string{"days"}, recheckChat},

	{"telegram login", "", "войти в аккаунт Telegram", 0, 0, nil, telegramLogin},
	{"telegram logout", "", "выйти из аккаунта Telegram", 0, 0, nil, telegramLogout},
	{"telegram dialogs", "", "чаты аккаунта, которые можно добавить", 0, 0, nil, telegramDialogs},

	{"search", "<запрос>", "найти сообщения", 1, -1, []string{"period", "chat", "limit", "offset"}, search},
	{"ask", "<вопрос>", "спросить по архиву", 1, -1, []string{"period", "chat"}, ask},
	{"hot", "", "горячие темы, по умолчанию за неделю", 0, 0, []string{"period", "limit"}, showHot},

	{"digest list", "", "дайджесты", 0, 0, []string{"status"}, listDigests},
	{"digest show", "<номер>", "дайджест целиком", 1, 1, nil, showDigest},
	{"digest create", "", "собрать черновик, по умолчанию за неделю", 0, 0, []string{"period", "target"}, createDigest},
	{"digest publish", "<номер>", "опубликовать черновик в канале", 1, 1, nil, publishDigest},
	{"digest reject", "<номер>", "отклонить черновик", 1, 1, nil, rejectDigest},

	{"jobs list", "", "расписание", 0, 0, nil, listJobs},
	{"jobs run", "<задание>", "запустить сейчас", 1, 1, nil, runJob},
	{"jobs set", "<задание> имя=значение…", "изменить cron, enabled", 2, -1, nil, setJob},

	{"media", "", "сколько файлов обработано и ждёт", 0, 0, nil, showMedia},

	{"backup now", "", "сделать резервную копию базы сейчас", 0, 0, nil, backupNow},
	{"backup list", "", "резервные копии базы", 0, 0, nil, listBackups},

	{"interests list", "", "интересы", 0, 0, nil, listInterests},
	{"interests set", "<имя>", "создать интерес или изменить его описание и примеры", 1, 1,
		[]string{"description", "positive", "negative"}, setInterest},
	{"interests example", "<имя> <текст>", "добавить пример", 2, -1, []string{"not"}, addExample},
	{"interests remove", "<имя>", "удалить интерес", 1, 1, nil, removeInterest},

	{"settings", "", "настройки", 0, 0, nil, showSettings},
	{"settings set", "имя=значение…", "изменить digest_target, digest_mode, digest_top_n, digest_tags",
		1, -1, nil, setSettings},

	{"reindex", "", "прочитать архив заново: один чат или весь", 0, 0, []string{"chat"}, reindex},
}

// The server

var queueNames = map[string]string{
	"media.voice": "голосовые", "media.video_note": "кружки", "media.audio": "аудио", "media.photo": "картинки",
	"media.document": "документы", "link": "ссылки", "outbox": "неотправленные события",
	"events": "события с ошибкой за неделю",
}

func showStatus(c *cli, _ []string) error {
	var s struct {
		Version  string `json:"version"`
		Services []struct {
			Name      string     `json:"name"`
			Alive     bool       `json:"alive"`
			At        *time.Time `json:"at"`
			StartedAt *time.Time `json:"started_at"`
		} `json:"services"`
		Collector *struct {
			Account string `json:"account"`
			Paused  bool   `json:"paused"`
			Chats   []struct {
				Phase   string `json:"phase"`
				Problem string `json:"problem"`
			} `json:"chats"`
			At *time.Time `json:"at"`
		} `json:"collector"`
		Queues []struct {
			Name    string `json:"name"`
			Pending int64  `json:"pending"`
			Failed  int64  `json:"failed"`
		} `json:"queues"`
		Messages int64 `json:"messages"`
	}
	if err := c.get("/v1/status", &s); err != nil {
		return err
	}
	return c.show(func() {
		c.println(fmt.Sprintf("Версия %s, сообщений: %d\n", line(s.Version), s.Messages))
		var rows [][]string
		for _, one := range s.Services {
			state := "работает"
			if !one.Alive {
				state = "НЕ ОТВЕЧАЕТ"
			}
			rows = append(rows, []string{line(one.Name), state, c.time(one.At), c.time(one.StartedAt)})
		}
		c.table([]string{"СЛУЖБА", "СОСТОЯНИЕ", "НА СВЯЗИ", "ЗАПУЩЕНА"}, rows, "Службы ещё не отзывались.")

		c.println("")
		if s.Collector == nil {
			c.println("Коллектор ещё ничего не сообщил.")
		} else {
			account, paused := "нет входа: hdctl telegram login", ""
			if s.Collector.Account == "signed_in" {
				account = "вход выполнен"
			}
			if s.Collector.Paused {
				paused = ", сбор на паузе"
			}
			live, troubled := 0, 0
			for _, chat := range s.Collector.Chats {
				if chat.Phase == "live" {
					live++
				}
				if chat.Problem != "" {
					troubled++
				}
			}
			c.println(fmt.Sprintf("Telegram: %s%s. Чатов: %d, на связи: %d, с проблемами: %d (данные от %s).",
				account, paused, len(s.Collector.Chats), live, troubled, c.time(s.Collector.At)))
		}

		c.println("")
		rows = nil
		for _, q := range s.Queues {
			name, ok := queueNames[q.Name]
			if !ok {
				name = line(q.Name)
			}
			if q.Pending != 0 || q.Failed != 0 {
				rows = append(rows, []string{name, strconv.FormatInt(q.Pending, 10), strconv.FormatInt(q.Failed, 10)})
			}
		}
		c.table([]string{"ОЧЕРЕДЬ", "ЖДЁТ", "ОШИБКИ"}, rows, "Очереди пусты.")
	})
}

func showMedia(c *cli, _ []string) error {
	var counts []struct {
		Type   string `json:"type"`
		Status string `json:"status"`
		Count  int64  `json:"count"`
	}
	if err := c.get("/v1/media", &counts); err != nil {
		return err
	}
	return c.show(func() {
		var rows [][]string
		for _, one := range counts {
			rows = append(rows, []string{line(one.Type), line(one.Status), strconv.FormatInt(one.Count, 10)})
		}
		c.table([]string{"ТИП", "СОСТОЯНИЕ", "ФАЙЛОВ"}, rows, "Файлов ещё нет.")
	})
}

func reindex(c *cli, _ []string) error {
	ids, err := c.chatIDs(c.chats)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		if err := c.confirm("Весь архив будет прочитан заново, это надолго."); err != nil {
			return err
		}
		if err := c.post("/v1/reindex", map[string]any{"chat_id": nil}, nil); err != nil {
			return err
		}
		return c.done("Архив перечитывается в фоне.")
	}
	for _, id := range ids {
		if err := c.post("/v1/reindex", map[string]any{"chat_id": id}, nil); err != nil {
			return err
		}
	}
	return c.done("Чат перечитывается в фоне.")
}

// The schedule

type job struct {
	Name      string     `json:"name"`
	Cron      string     `json:"cron"`
	Enabled   bool       `json:"enabled"`
	Misfire   string     `json:"misfire"`
	LastRunAt *time.Time `json:"last_run_at"`
	NextRunAt *time.Time `json:"next_run_at"`
}

func (c *cli) jobTable(jobs []job) {
	late := map[string]string{"skip": "пропустить", "run_once": "запустить"}
	var rows [][]string
	for _, j := range jobs {
		rows = append(rows, []string{
			line(j.Name), line(j.Cron), yes(j.Enabled), orDash(late[j.Misfire]), c.time(j.LastRunAt), c.time(j.NextRunAt),
		})
	}
	c.table([]string{"ЗАДАНИЕ", "CRON", "ВКЛЮЧЕНО", "ЕСЛИ ОПОЗДАЛО", "ПОСЛЕДНИЙ РАЗ", "СЛЕДУЮЩИЙ"}, rows, "Заданий нет.")
}

func listJobs(c *cli, _ []string) error {
	var jobs []job
	if err := c.get("/v1/jobs", &jobs); err != nil {
		return err
	}
	return c.show(func() { c.jobTable(jobs) })
}

func runJob(c *cli, args []string) error {
	if err := c.post("/v1/jobs/"+url.PathEscape(args[0])+"/run", nil, nil); err != nil {
		return err
	}
	return c.done("Задание запущено.")
}

func setJob(c *cli, args []string) error {
	body, err := assignments(args[1:], map[string]kind{"cron": word, "enabled": yesNo})
	if err != nil {
		return err
	}
	var changed job
	path := "/v1/jobs/" + url.PathEscape(args[0])
	if err := c.call(c.control, http.MethodPatch, path, body, &changed, usual); err != nil {
		return err
	}
	return c.show(func() { c.jobTable([]job{changed}) })
}

// The interests

type interest struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Positive    []string `json:"positive"`
	Negative    []string `json:"negative"`
}

func (c *cli) printInterest(i interest) {
	c.println(line(i.Name) + ": " + orDash(line(i.Description)))
	for _, text := range i.Positive {
		c.println("  + " + cut(text, 110))
	}
	for _, text := range i.Negative {
		c.println("  - " + cut(text, 110))
	}
}

func listInterests(c *cli, _ []string) error {
	var all []interest
	if err := c.get("/v1/interests", &all); err != nil {
		return err
	}
	return c.show(func() {
		if len(all) == 0 {
			c.println("Интересов нет. Добавьте: hdctl interests set <имя> --description \"...\"")
		}
		for _, one := range all {
			c.printInterest(one)
		}
	})
}

// setInterest keeps the parts of an existing interest that were not given.
func setInterest(c *cli, args []string) error {
	var all []interest
	if err := c.get("/v1/interests", &all); err != nil {
		return err
	}
	wanted := interest{Positive: []string{}, Negative: []string{}}
	for _, one := range all {
		if one.Name == args[0] {
			wanted = one
		}
	}
	if c.description != "" {
		wanted.Description = c.description
	}
	if len(c.positive) > 0 {
		wanted.Positive = c.positive
	}
	if len(c.negative) > 0 {
		wanted.Negative = c.negative
	}
	body := map[string]any{
		"description": wanted.Description, "positive": wanted.Positive, "negative": wanted.Negative,
	}
	var saved interest
	path := "/v1/interests/" + url.PathEscape(args[0])
	if err := c.call(c.control, http.MethodPut, path, body, &saved, usual); err != nil {
		return err
	}
	return c.show(func() { c.printInterest(saved) })
}

func addExample(c *cli, args []string) error {
	var saved interest
	body := map[string]any{"text": strings.Join(args[1:], " "), "positive": !c.not}
	if err := c.post("/v1/interests/"+url.PathEscape(args[0])+"/examples", body, &saved); err != nil {
		return err
	}
	return c.show(func() { c.printInterest(saved) })
}

func removeInterest(c *cli, args []string) error {
	if err := c.confirm(fmt.Sprintf("Интерес «%s» и его примеры будут удалены.", line(args[0]))); err != nil {
		return err
	}
	path := "/v1/interests/" + url.PathEscape(args[0])
	if err := c.call(c.control, http.MethodDelete, path, nil, nil, usual); err != nil {
		return err
	}
	return c.done("Интерес удалён.")
}

// The settings

type serverSettings struct {
	Target string   `json:"digest_target"`
	Mode   string   `json:"digest_mode"`
	TopN   int      `json:"digest_top_n"`
	Tags   []string `json:"digest_tags"`
}

func (c *cli) printSettings(s serverSettings) {
	c.table([]string{"НАСТРОЙКА", "ЗНАЧЕНИЕ"}, [][]string{
		{"digest_target", orDash(line(s.Target))},
		{"digest_mode", line(s.Mode)},
		{"digest_top_n", strconv.Itoa(s.TopN)},
		{"digest_tags", orDash(line(strings.Join(s.Tags, ", ")))},
	}, "")
}

func showSettings(c *cli, _ []string) error {
	var s serverSettings
	if err := c.get("/v1/settings", &s); err != nil {
		return err
	}
	return c.show(func() { c.printSettings(s) })
}

func setSettings(c *cli, args []string) error {
	body, err := assignments(args, map[string]kind{
		"digest_target": word, "digest_mode": word, "digest_top_n": number, "digest_tags": words,
	})
	if err != nil {
		return err
	}
	var s serverSettings
	change := func() error { return c.call(c.control, http.MethodPatch, "/v1/settings", body, &s, usual) }
	err = change()
	var known *apiError
	if errors.As(err, &known) && known.Code == "confirmation_required" {
		// The server knows better which changes are dangerous.
		err = c.confirm("В режиме auto дайджесты публикуются в канале сами, через 6 часов после черновика.")
		if err != nil {
			return err
		}
		body["confirm"] = true
		err = change()
	}
	if err != nil {
		return err
	}
	return c.show(func() { c.printSettings(s) })
}
