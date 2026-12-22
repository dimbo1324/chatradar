// Command hdctl is the command line of the owner over control-api and agent.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/dimbo1324/chatradar/backend/internal/config"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "Ошибка: "+line(err.Error()))
		os.Exit(1)
	}
}

// cli is one run of the program.
type cli struct {
	options
	in      *bufio.Reader
	out     io.Writer
	notes   io.Writer // Questions and remarks: they must not get into a pipe.
	control *client
	agent   *client
	loc     *time.Location
	raw     []byte // The last answer, for --json.
}

func run(args []string, in io.Reader, out, notes io.Writer) error {
	words, o, used, err := parse(args)
	if err != nil {
		return err
	}
	if len(words) == 0 || words[0] == "help" {
		usage(out, commands)
		if len(words) == 0 && !o.help {
			return errors.New("не указана команда")
		}
		return nil
	}
	cmd, rest, found := find(words)
	if !found {
		near := group(words[0])
		if len(near) == 0 {
			return fmt.Errorf("нет команды %q, список: hdctl help", words[0])
		}
		usage(out, near)
		if o.help {
			return nil
		}
		return errors.New("такой команды нет, выберите одну из списка")
	}
	if o.help {
		usage(out, []command{cmd})
		return nil
	}
	if err := cmd.check(rest, used); err != nil {
		return err
	}

	var env config.Env
	c := &cli{options: o, in: bufio.NewReader(in), out: out, notes: notes, loc: env.Location()}
	token := env.Required("INTERNAL_TOKEN")
	c.control = newClient("control-api", env.String("CONTROL_API_URL", "http://localhost:8080"), token)
	c.agent = newClient("agent", env.String("AGENT_URL", "http://localhost:8090"), token)
	if err := env.Err(); err != nil {
		return err
	}
	return cmd.run(c, rest)
}

// ask reads a line the owner types. An empty one is asked for again.
func (c *cli) ask(question string) (string, error) {
	for {
		_, _ = fmt.Fprint(c.notes, question)
		answer, err := c.in.ReadString('\n')
		if answer = strings.TrimSpace(answer); answer != "" {
			return answer, nil
		}
		if err != nil {
			return "", errors.New("ввод прерван")
		}
	}
}

// confirm lets a dangerous action go on only after a typed yes, or with --yes.
func (c *cli) confirm(question string) error {
	if c.yes {
		return nil
	}
	answer, err := c.ask(question + "\nВведите «да», чтобы продолжить: ")
	if err != nil {
		return err
	}
	switch strings.ToLower(answer) {
	case "да", "yes":
		return nil
	}
	return errors.New("отменено")
}
