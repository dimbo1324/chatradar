package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	usual = 30 * time.Second
	// Telegram and the model take their time.
	long     = 2 * time.Minute
	longest  = 15 * time.Minute
	maxReply = 64 << 20
)

// client talks to one service.
type client struct {
	name  string
	base  string
	token string
}

func newClient(name, base, token string) *client {
	return &client{name: name, base: strings.TrimRight(base, "/"), token: token}
}

// apiError is an error the service told.
type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *apiError) Error() string {
	if e.Message == "" {
		return e.Code
	}
	return e.Message
}

func (cl *client) do(method, path string, body any, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, cl.base+path, payload)
	if err != nil {
		return nil, fmt.Errorf("неверный адрес %s", cl.name)
	}
	req.Header.Set("Authorization", "Bearer "+cl.token)
	req.Header.Set("X-Actor", "cli")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		var detailed *url.Error
		if errors.As(err, &detailed) {
			err = detailed.Err
		}
		return nil, fmt.Errorf("%s не отвечает (%s): %w", cl.name, cl.base, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxReply))
	if err != nil {
		return nil, fmt.Errorf("ответ %s оборвался: %w", cl.name, err)
	}
	if resp.StatusCode == http.StatusOK {
		return data, nil
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("%s не принял токен: проверьте CHATRADAR_INTERNAL_TOKEN", cl.name)
	}
	var known apiError
	if json.Unmarshal(data, &known) != nil || known.Code == "" {
		return nil, fmt.Errorf("%s ответил кодом %d", cl.name, resp.StatusCode)
	}
	return nil, &known
}

// call makes a request and decodes the answer into out, when it is given.
func (c *cli) call(cl *client, method, path string, body, out any, timeout time.Duration) error {
	data, err := cl.do(method, path, body, timeout)
	if err != nil {
		return err
	}
	c.raw = data
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s ответил непонятно", cl.name)
	}
	return nil
}

func (c *cli) get(path string, out any) error {
	return c.call(c.control, http.MethodGet, path, nil, out, usual)
}

func (c *cli) post(path string, body, out any) error {
	return c.call(c.control, http.MethodPost, path, body, out, usual)
}

func withQuery(path string, query url.Values) string {
	if len(query) == 0 {
		return path
	}
	return path + "?" + query.Encode()
}
