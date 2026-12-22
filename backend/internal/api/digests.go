package api

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dimbo1324/chatradar/backend/internal/chats"
	"github.com/dimbo1324/chatradar/backend/internal/digest"
	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/outbox"
	"github.com/dimbo1324/chatradar/backend/internal/period"
	"github.com/dimbo1324/chatradar/backend/internal/settings"
	"github.com/dimbo1324/chatradar/backend/internal/web"
)

const maxItems = 20

func (s *Server) listDigests(r *http.Request) (any, error) {
	status := r.URL.Query().Get("status")
	known := []string{"", digest.Draft, digest.Approved, digest.Published, digest.Rejected}
	if !slices.Contains(known, status) {
		return nil, web.BadRequest("status: draft, approved, published или rejected")
	}
	return digest.List(r.Context(), s.db, status)
}

func (s *Server) getDigest(r *http.Request) (any, error) {
	id, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	return digest.Get(r.Context(), s.db, id)
}

// period reads words such as "week"; nothing said is the last week.
func (s *Server) period(words string) (period.Period, error) {
	if strings.TrimSpace(words) == "" {
		words = "week"
	}
	p, err := period.Parse(words, time.Now().In(s.loc))
	if err != nil {
		return p, web.BadRequest(err.Error())
	}
	return p, nil
}

// target checks the channel for the digests. Empty is allowed: none.
func target(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", nil
	}
	clean, err := chats.Normalize(ref)
	if err != nil || strings.HasPrefix(clean, "https://") { // A bot cannot post by an invite link.
		return "", web.BadRequest("канал для дайджеста: нужен @username или id")
	}
	return clean, nil
}

func (s *Server) createDigest(r *http.Request, p params) (any, error) {
	body, err := web.Read[struct {
		Period string `json:"period"`
		Target string `json:"target"`
	}](r)
	if err != nil {
		return nil, err
	}
	chosen, err := s.period(body.Period)
	if err != nil {
		return nil, err
	}
	channel, err := target(body.Target)
	if err != nil {
		return nil, err
	}
	p["from"], p["to"] = chosen.From.UTC(), chosen.To.UTC()
	job := event.PeriodJob{From: chosen.From.UTC(), To: chosen.To.UTC(), Target: channel}
	return web.OK, outbox.Add(r.Context(), s.db, s.source, event.JobDigestBuild, job)
}

func (s *Server) publishDigest(r *http.Request, p params) (any, error) {
	id, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	p["id"] = id
	set, err := settings.Load(r.Context(), s.db)
	if err != nil {
		return nil, err
	}
	return digest.Approve(r.Context(), s.db, id, set.DigestTarget)
}

func (s *Server) rejectDigest(r *http.Request, p params) (any, error) {
	id, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	p["id"] = id
	return digest.Reject(r.Context(), s.db, id)
}

func (s *Server) removeDigestItem(r *http.Request, p params) (any, error) {
	id, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		return nil, web.BadRequest("n: нужно число")
	}
	p["id"], p["item"] = id, n
	return digest.RemoveItem(r.Context(), s.db, id, n)
}

func (s *Server) editDigest(r *http.Request, p params) (any, error) {
	id, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	p["id"] = id
	body, err := web.Read[struct {
		Title string        `json:"title"`
		Items []digest.Item `json:"items"`
	}](r)
	if err != nil {
		return nil, err
	}
	p["items"] = len(body.Items)
	if err := checkItems(body.Items); err != nil {
		return nil, err
	}
	return digest.Edit(r.Context(), s.db, id, strings.TrimSpace(body.Title), body.Items)
}

// checkItems also replaces the links nobody gave with an empty list.
func checkItems(items []digest.Item) error {
	if len(items) > maxItems {
		return web.BadRequest("items: не больше " + strconv.Itoa(maxItems))
	}
	for i := range items {
		item := &items[i]
		if strings.TrimSpace(item.Title) == "" || strings.TrimSpace(item.Text) == "" {
			return web.BadRequest("items: у каждого пункта должны быть title и text")
		}
		if item.Links == nil {
			item.Links = []digest.Link{}
		}
		for _, link := range item.Links {
			if !strings.HasPrefix(link.URL, "https://") && !strings.HasPrefix(link.URL, "http://") {
				return web.BadRequest("items: ссылка должна начинаться с http:// или https://")
			}
		}
	}
	return nil
}

func (s *Server) rateDigest(r *http.Request, p params) (any, error) {
	id, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	body, err := web.Read[struct {
		Item    int `json:"item"`
		Verdict int `json:"verdict"`
	}](r)
	if err != nil {
		return nil, err
	}
	p["id"], p["item"], p["verdict"] = id, body.Item, body.Verdict
	if body.Verdict != 1 && body.Verdict != -1 {
		return nil, web.BadRequest("verdict: 1 или -1")
	}
	return web.OK, digest.Rate(r.Context(), s.db, id, body.Item, body.Verdict)
}

func (s *Server) digestPublished(r *http.Request, p params) (any, error) {
	id, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	body, err := web.Read[struct {
		MessageIDs []int64 `json:"message_ids"`
	}](r)
	if err != nil {
		return nil, err
	}
	p["id"], p["messages"] = id, len(body.MessageIDs)
	return digest.MarkPublished(r.Context(), s.db, id, body.MessageIDs)
}
