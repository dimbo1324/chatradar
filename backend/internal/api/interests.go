package api

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/dimbo1324/chatradar/backend/internal/web"
)

// interest is a subject the owner follows. The enricher compares messages with its examples.
type interest struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Positive    []string `json:"positive"`
	Negative    []string `json:"negative"`
}

const (
	interestColumns = `name, description, positive, negative`
	maxExamples     = 100
	maxExampleRunes = 2000
)

var errNoInterest = web.NotFound("такого интереса нет")

func (s *Server) listInterests(r *http.Request) (any, error) {
	rows, err := s.db.Query(r.Context(), `SELECT `+interestColumns+` FROM interests ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[interest])
}

func interestName(r *http.Request) (string, error) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" || utf8.RuneCountInString(name) > 64 {
		return "", web.BadRequest("название интереса: от 1 до 64 знаков")
	}
	return name, nil
}

// examples drops empty lines and repetitions.
func examples(in []string) ([]string, error) {
	out, seen := []string{}, map[string]bool{}
	for _, text := range in {
		text = strings.TrimSpace(text)
		if text == "" || seen[text] {
			continue
		}
		if utf8.RuneCountInString(text) > maxExampleRunes {
			return nil, web.BadRequest("пример длиннее 2000 знаков")
		}
		seen[text] = true
		out = append(out, text)
	}
	if len(out) > maxExamples {
		return nil, web.BadRequest("примеров больше 100")
	}
	return out, nil
}

func (s *Server) saveInterest(r *http.Request, p params) (any, error) {
	name, err := interestName(r)
	if err != nil {
		return nil, err
	}
	body, err := web.Read[struct {
		Description string   `json:"description"`
		Positive    []string `json:"positive"`
		Negative    []string `json:"negative"`
	}](r)
	if err != nil {
		return nil, err
	}
	positive, err := examples(body.Positive)
	if err != nil {
		return nil, err
	}
	negative, err := examples(body.Negative)
	if err != nil {
		return nil, err
	}
	description := strings.TrimSpace(body.Description)
	if utf8.RuneCountInString(description) > maxExampleRunes {
		return nil, web.BadRequest("описание длиннее 2000 знаков")
	}
	if description == "" && len(positive) == 0 {
		return nil, web.BadRequest("нужно описание или хотя бы один пример")
	}
	p["positive"], p["negative"] = len(positive), len(negative)
	rows, err := s.db.Query(r.Context(), `INSERT INTO interests (name, description, positive, negative)
		VALUES ($1, $2, $3, $4) ON CONFLICT (name) DO UPDATE SET description = excluded.description,
			positive = excluded.positive, negative = excluded.negative, updated_at = now()
		RETURNING `+interestColumns, name, description, positive, negative)
	if err != nil {
		return nil, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[interest])
}

func (s *Server) removeInterest(r *http.Request, _ params) (any, error) {
	name, err := interestName(r)
	if err != nil {
		return nil, err
	}
	tag, err := s.db.Exec(r.Context(), `DELETE FROM interests WHERE name = $1`, name)
	if err == nil && tag.RowsAffected() == 0 {
		err = errNoInterest
	}
	return web.OK, err
}

func (s *Server) addExample(r *http.Request, p params) (any, error) {
	name, err := interestName(r)
	if err != nil {
		return nil, err
	}
	body, err := web.Read[struct {
		Text     string `json:"text"`
		Positive bool   `json:"positive"`
	}](r)
	if err != nil {
		return nil, err
	}
	p["positive"] = body.Positive
	added, err := examples([]string{body.Text})
	if err != nil {
		return nil, err
	}
	if len(added) == 0 {
		return nil, web.BadRequest("text: пустой пример")
	}

	// The same text on the other side moves over.
	to, from := "positive", "negative"
	if !body.Positive {
		to, from = from, to
	}
	ctx := r.Context()
	var saved interest
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `UPDATE interests SET `+to+` = array_append(array_remove(`+to+`, $2::text), $2::text),
			`+from+` = array_remove(`+from+`, $2::text), updated_at = now() WHERE name = $1 RETURNING `+interestColumns,
			name, added[0])
		if err != nil {
			return err
		}
		if saved, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[interest]); err != nil {
			return err
		}
		if max(len(saved.Positive), len(saved.Negative)) > maxExamples {
			return web.BadRequest("примеров больше 100")
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoInterest
	}
	return saved, err
}
