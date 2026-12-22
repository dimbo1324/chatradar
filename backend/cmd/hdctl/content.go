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

type hit struct {
	ChatTitle string     `json:"chat_title"`
	Date      *time.Time `json:"date"`
	Snippet   string     `json:"snippet"`
	Link      string     `json:"link"`
	Copies    int        `json:"copies"`
}

func (c *cli) printHit(place int, h hit) {
	head := fmt.Sprintf("[%d] %s, %s", place, cut(h.ChatTitle, 60), c.time(h.Date))
	if h.Copies > 0 {
		head += fmt.Sprintf(", копий: %d", h.Copies)
	}
	c.println(head)
	if h.Snippet != "" {
		c.println("    " + cut(h.Snippet, 300))
	}
	if h.Link != "" {
		c.println("    " + line(h.Link))
	}
}

func search(c *cli, args []string) error {
	ids, err := c.chatIDs(c.chats)
	if err != nil {
		return err
	}
	query := url.Values{
		"q": {strings.Join(args, " ")}, "limit": {strconv.Itoa(c.limit)}, "offset": {strconv.Itoa(c.offset)},
	}
	if c.period != "" {
		query.Set("period", c.period)
	}
	for _, id := range ids {
		query.Add("chat", strconv.FormatInt(id, 10))
	}
	var page struct {
		Hits     []hit `json:"hits"`
		More     bool  `json:"more"`
		Degraded bool  `json:"degraded"`
	}
	if err := c.call(c.agent, http.MethodGet, withQuery("/v1/search", query), nil, &page, long); err != nil {
		return err
	}
	return c.show(func() {
		if page.Degraded {
			c.println("Поиск по смыслу сейчас недоступен, только по словам.\n")
		}
		if len(page.Hits) == 0 {
			c.println("Ничего не нашлось.")
		}
		for i, h := range page.Hits {
			c.printHit(c.offset+i+1, h)
		}
		if page.More {
			c.println(fmt.Sprintf("\nЕсть ещё: --offset %d", c.offset+len(page.Hits)))
		}
	})
}

func ask(c *cli, args []string) error {
	ids, err := c.chatIDs(c.chats)
	if err != nil {
		return err
	}
	var answer struct {
		Answer    string `json:"answer"`
		Citations []hit  `json:"citations"`
		Model     string `json:"model"`
	}
	body := map[string]any{"question": strings.Join(args, " "), "period": c.period, "chats": ids}
	if err := c.call(c.agent, http.MethodPost, "/v1/ask", body, &answer, longest); err != nil {
		return err
	}
	return c.show(func() {
		c.println(printable(answer.Answer))
		if len(answer.Citations) > 0 {
			c.println("\nИсточники:")
		}
		for i, h := range answer.Citations {
			c.printHit(i+1, h)
		}
		c.println("\nМодель: " + orDash(line(answer.Model)))
	})
}

func showHot(c *cli, _ []string) error {
	query := url.Values{"limit": {strconv.Itoa(c.limit)}}
	if c.period != "" {
		query.Set("period", c.period)
	}
	var items []struct {
		Rank      int     `json:"rank"`
		ChatTitle string  `json:"chat_title"`
		Link      string  `json:"link"`
		Title     string  `json:"title"`
		Score     float64 `json:"score"`
		Features  struct {
			Msgs      int `json:"msgs"`
			Authors   int `json:"authors"`
			Reactions int `json:"reactions"`
		} `json:"features"`
	}
	if err := c.call(c.control, http.MethodGet, withQuery("/v1/hot", query), nil, &items, long); err != nil {
		return err
	}
	return c.show(func() {
		if len(items) == 0 {
			c.println("За этот период ничего заметного.")
		}
		for _, i := range items {
			c.println(fmt.Sprintf("%d. %s", i.Rank, cut(i.Title, 160)))
			c.println(fmt.Sprintf("   %s, сообщений: %d, участников: %d, реакций: %d, оценка: %.1f",
				cut(i.ChatTitle, 60), i.Features.Msgs, i.Features.Authors, i.Features.Reactions, i.Score))
			if i.Link != "" {
				c.println("   " + line(i.Link))
			}
		}
	})
}

// The digests

type digest struct {
	ID        int64      `json:"id"`
	From      *time.Time `json:"period_from"`
	To        *time.Time `json:"period_to"`
	Target    string     `json:"target"`
	Status    string     `json:"status"`
	Title     string     `json:"title"`
	CreatedAt *time.Time `json:"created_at"`
	Items     []struct {
		Title string `json:"title"`
		Text  string `json:"text"`
		Links []struct {
			Title string `json:"title"`
			URL   string `json:"url"`
		} `json:"links"`
	} `json:"items"`
}

var digestStatuses = map[string]string{
	"draft": "черновик", "approved": "ждёт публикации", "published": "опубликован", "rejected": "отклонён",
}

func digestPath(arg string) (string, error) {
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil || id < 1 {
		return "", errors.New("нужен номер дайджеста: hdctl digest list")
	}
	return "/v1/digests/" + strconv.FormatInt(id, 10), nil
}

func listDigests(c *cli, _ []string) error {
	query := url.Values{}
	if c.status != "" {
		query.Set("status", c.status)
	}
	var all []digest
	if err := c.get(withQuery("/v1/digests", query), &all); err != nil {
		return err
	}
	return c.show(func() {
		var rows [][]string
		for _, d := range all {
			rows = append(rows, []string{
				strconv.FormatInt(d.ID, 10), orDash(digestStatuses[d.Status]), cut(d.Title, 60),
				strconv.Itoa(len(d.Items)), orDash(line(d.Target)), c.time(d.CreatedAt),
			})
		}
		c.table([]string{"№", "СОСТОЯНИЕ", "ЗАГОЛОВОК", "ПУНКТОВ", "КАНАЛ", "СОЗДАН"}, rows, "Дайджестов нет.")
	})
}

func (c *cli) printDigest(d digest) {
	c.println(fmt.Sprintf("№%d, %s, канал: %s", d.ID, orDash(digestStatuses[d.Status]), orDash(line(d.Target))))
	c.println(fmt.Sprintf("Период: %s — %s\n", c.time(d.From), c.time(d.To)))
	c.println(line(d.Title))
	for i, item := range d.Items {
		c.println(fmt.Sprintf("\n%d. %s\n%s", i+1, line(item.Title), printable(item.Text)))
		for _, link := range item.Links {
			c.println("   " + line(link.Title) + ": " + line(link.URL))
		}
	}
}

func showDigest(c *cli, args []string) error {
	path, err := digestPath(args[0])
	if err != nil {
		return err
	}
	var d digest
	if err := c.get(path, &d); err != nil {
		return err
	}
	return c.show(func() { c.printDigest(d) })
}

func createDigest(c *cli, _ []string) error {
	period := c.period
	if period == "" {
		period = "week"
	}
	if err := c.post("/v1/digests", map[string]any{"period": period, "target": c.target}, nil); err != nil {
		return err
	}
	return c.done("Черновик собирается в фоне: hdctl digest list")
}

func publishDigest(c *cli, args []string) error {
	path, err := digestPath(args[0])
	if err != nil {
		return err
	}
	var d digest
	if err := c.get(path, &d); err != nil {
		return err
	}
	channel := "канале из настроек"
	if d.Target != "" {
		channel = "канале " + line(d.Target)
	}
	err = c.confirm(fmt.Sprintf("Дайджест «%s», пунктов: %d, будет опубликован в %s.",
		cut(d.Title, 80), len(d.Items), channel))
	if err != nil {
		return err
	}
	if err := c.post(path+"/publish", nil, &d); err != nil {
		return err
	}
	return c.done("Дайджест передан боту для публикации.")
}

func rejectDigest(c *cli, args []string) error {
	path, err := digestPath(args[0])
	if err != nil {
		return err
	}
	if err := c.post(path+"/reject", nil, nil); err != nil {
		return err
	}
	return c.done("Дайджест отклонён.")
}
