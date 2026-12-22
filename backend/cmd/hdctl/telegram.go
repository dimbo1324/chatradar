package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
)

type loginStep struct {
	Step        string `json:"step"`
	Problem     string `json:"problem"`
	WaitSeconds int    `json:"wait_seconds"`
}

var loginProblems = map[string]string{
	"phone_invalid":    "Telegram не знает такого номера",
	"phone_banned":     "этот номер заблокирован в Telegram",
	"code_invalid":     "неверный код",
	"code_expired":     "код устарел, начните заново",
	"password_invalid": "неверный пароль",
	"not_started":      "вход не был начат, начните заново",
	"not_authorized":   "Telegram не подтвердил вход",
	"telegram_error":   "Telegram вернул ошибку",
}

func (s loginStep) problem() string {
	if s.Problem == "flood_wait" {
		return fmt.Sprintf("Telegram просит подождать %d мин", (s.WaitSeconds+59)/60)
	}
	if text, ok := loginProblems[s.Problem]; ok {
		return text
	}
	return line(s.Problem)
}

func (c *cli) loginStep(path string, body map[string]any) (loginStep, error) {
	var step loginStep
	err := c.call(c.control, http.MethodPost, "/v1/telegram/login/"+path, body, &step, long)
	return step, err
}

// telegramLogin asks for everything itself: an argument would stay in the history of the shell.
func telegramLogin(c *cli, _ []string) error {
	phone, err := c.ask("Номер телефона с кодом страны: ")
	if err != nil {
		return err
	}
	step, err := c.loginStep("start", map[string]any{"phone": phone})
	for err == nil {
		if step.Step == "signed_in" {
			c.println("Вход выполнен, коллектор начинает работу.")
			return nil
		}
		if step.Problem != "" && step.Step != "failed" {
			c.println("Не получилось: " + step.problem() + ".")
		}
		var answer string
		switch step.Step {
		case "code_sent":
			if answer, err = c.ask("Код, который прислал Telegram: "); err == nil {
				step, err = c.loginStep("code", map[string]any{"code": answer})
			}
		case "password_needed":
			if answer, err = c.askSecret("Пароль двухэтапной проверки: "); err == nil {
				step, err = c.loginStep("password", map[string]any{"password": answer})
			}
		default:
			if step.Problem == "" {
				return errors.New("войти не удалось")
			}
			return errors.New("войти не удалось: " + step.problem())
		}
	}
	return err
}

// askSecret reads a line that the terminal does not show, when the terminal can do that.
func (c *cli) askSecret(question string) (string, error) {
	restore, hidden := hideInput()
	if !hidden {
		_, _ = fmt.Fprintln(c.notes, "Внимание: скрыть ввод здесь не получится, пароль будет виден на экране.")
	} else {
		// Ctrl+C must not leave the terminal silent.
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		go func() {
			if _, interrupted := <-stop; interrupted {
				restore()
				os.Exit(130)
			}
		}()
		defer func() {
			signal.Stop(stop)
			close(stop)
			restore()
			_, _ = fmt.Fprintln(c.notes)
		}()
	}
	_, _ = fmt.Fprint(c.notes, question)
	secret, _ := c.in.ReadString('\n')
	if secret = strings.TrimRight(secret, "\r\n"); secret == "" { // Spaces may belong to a password.
		return "", errors.New("ввод прерван")
	}
	return secret, nil
}

func telegramLogout(c *cli, _ []string) error {
	err := c.confirm("Сеанс Telegram будет завершён, сбор остановится до нового входа.")
	if err != nil {
		return err
	}
	err = c.call(c.control, http.MethodPost, "/v1/telegram/logout", map[string]any{"confirm": true}, nil, long)
	if err != nil {
		return err
	}
	return c.done("Выход выполнен.")
}

func telegramDialogs(c *cli, _ []string) error {
	var dialogs []struct {
		ChatID   int64  `json:"chat_id"`
		Title    string `json:"title"`
		Username string `json:"username"`
		Kind     string `json:"kind"`
	}
	if err := c.call(c.control, http.MethodGet, "/v1/telegram/dialogs", nil, &dialogs, long); err != nil {
		return err
	}
	return c.show(func() {
		var rows [][]string
		for _, d := range dialogs {
			name := "—"
			if d.Username != "" {
				name = "@" + line(d.Username)
			}
			rows = append(rows, []string{strconv.FormatInt(d.ChatID, 10), name, line(d.Kind), cut(d.Title, 60)})
		}
		c.table([]string{"ID", "ИМЯ", "ВИД", "НАЗВАНИЕ"}, rows, "Чатов нет.")
	})
}
