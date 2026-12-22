package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// options are the flags of all commands together; every command names those it takes.
type options struct {
	help, json, yes  bool
	period           string
	chats            list
	limit, offset    int
	tags, lang       string
	localOnly, purge bool
	days             int
	target, status   string
	description      string
	positive         list
	negative         list
	not              bool
}

// list is a flag that may be given several times.
type list []string

func (l *list) String() string { return strings.Join(*l, ", ") }

func (l *list) Set(s string) error {
	*l = append(*l, s)
	return nil
}

func newFlags(o *options) *flag.FlagSet {
	fs := flag.NewFlagSet("hdctl", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&o.help, "help", false, "справка")
	fs.BoolVar(&o.help, "h", false, "справка")
	fs.BoolVar(&o.json, "json", false, "ответ сервера как есть, в JSON")
	fs.BoolVar(&o.yes, "yes", false, "не спрашивать подтверждения")
	fs.StringVar(&o.period, "period", "", "период: неделя, «прошлый месяц», 2026-10-01..2026-10-15")
	fs.Var(&o.chats, "chat", "чат: @имя, id или название; можно несколько раз")
	fs.IntVar(&o.limit, "limit", 10, "сколько показать")
	fs.IntVar(&o.offset, "offset", 0, "сколько пропустить")
	fs.StringVar(&o.tags, "tags", "", "метки через запятую")
	fs.StringVar(&o.lang, "lang", "", "основной язык чата: ru, es, en")
	fs.BoolVar(&o.localOnly, "local-only", false, "чат читает только локальная модель")
	fs.BoolVar(&o.purge, "purge", false, "убрать и из индекса; архив остаётся")
	fs.IntVar(&o.days, "days", 0, "за сколько дней")
	fs.StringVar(&o.target, "target", "", "канал для публикации")
	fs.StringVar(&o.status, "status", "", "draft, approved, published или rejected")
	fs.StringVar(&o.description, "description", "", "описание интереса")
	fs.Var(&o.positive, "positive", "пример того, что интересно; можно несколько раз")
	fs.Var(&o.negative, "negative", "пример того, что не интересно; можно несколько раз")
	fs.BoolVar(&o.not, "not", false, "это пример того, что не интересно")
	return fs
}

// global flags go with every command.
var global = []string{"help", "h", "json", "yes"}

// parse separates the flags, which may stand anywhere, from the words. It also returns the names of the given flags.
func parse(args []string) (words []string, o options, used []string, err error) {
	fs := newFlags(&o)
	for len(args) > 0 {
		arg := args[0]
		if arg == "--" {
			words = append(words, args[1:]...)
			break
		}
		_, notNumber := strconv.ParseInt(arg, 10, 64) // -1001234567890 is a chat, not a flag.
		if arg == "-" || !strings.HasPrefix(arg, "-") || notNumber == nil {
			words, args = append(words, arg), args[1:]
			continue
		}
		name, _, withValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		f := fs.Lookup(name)
		if f == nil {
			return nil, o, nil, fmt.Errorf("нет флага %s; слово, которое начинается с дефиса, пишите после --", arg)
		}
		n := 1
		if boolean, ok := f.Value.(interface{ IsBoolFlag() bool }); !withValue && (!ok || !boolean.IsBoolFlag()) {
			if n = 2; len(args) < n {
				return nil, o, nil, fmt.Errorf("флагу --%s нужно значение", name)
			}
		}
		if err := fs.Parse(args[:n]); err != nil {
			return nil, o, nil, fmt.Errorf("неверное значение флага --%s", name)
		}
		args = args[n:]
	}
	fs.Visit(func(f *flag.Flag) { used = append(used, f.Name) })
	return words, o, used, nil
}

// command is one thing hdctl can do.
type command struct {
	name     string // One word or two.
	args     string
	help     string
	min, max int // How many words come after the name; -1 is any number.
	flags    []string
	run      func(c *cli, args []string) error
}

func find(words []string) (command, []string, bool) {
	for n := min(2, len(words)); n > 0; n-- {
		name := strings.Join(words[:n], " ")
		for _, cmd := range commands {
			if cmd.name == name {
				return cmd, words[n:], true
			}
		}
	}
	return command{}, nil, false
}

func group(word string) []command {
	var out []command
	for _, cmd := range commands {
		if strings.HasPrefix(cmd.name, word+" ") {
			out = append(out, cmd)
		}
	}
	return out
}

func (cmd command) check(args, used []string) error {
	for _, name := range used {
		if !slices.Contains(global, name) && !slices.Contains(cmd.flags, name) {
			return fmt.Errorf("команда %s не знает флага --%s", cmd.name, name)
		}
	}
	if len(args) < cmd.min || cmd.max >= 0 && len(args) > cmd.max {
		return errors.New("нужно так: hdctl " + strings.TrimSpace(cmd.name+" "+cmd.args))
	}
	return nil
}

func usage(w io.Writer, shown []command) {
	fs := newFlags(&options{})
	_, _ = fmt.Fprintln(w, "Использование: hdctl <команда> [аргументы] [флаги]")
	flags := slices.Clone(global[2:])
	rows := make([][]string, 0, len(shown))
	for _, cmd := range shown {
		rows = append(rows, []string{"  " + strings.TrimSpace(cmd.name+" "+cmd.args), cmd.help})
		for _, name := range cmd.flags {
			if !slices.Contains(flags, name) {
				flags = append(flags, name)
			}
		}
	}
	_, _ = fmt.Fprintln(w, "\nКоманды:")
	table(w, nil, rows)
	rows = rows[:0]
	for _, name := range flags {
		rows = append(rows, []string{"  --" + name, fs.Lookup(name).Usage})
	}
	_, _ = fmt.Fprintln(w, "\nФлаги:")
	table(w, nil, rows)
	_, _ = fmt.Fprintln(w, "\nПеременные: CHATRADAR_CONTROL_API_URL, CHATRADAR_AGENT_URL, CHATRADAR_INTERNAL_TOKEN "+
		"или CHATRADAR_INTERNAL_TOKEN_FILE.")
}

// kind is the type of a value in name=value.
type kind int

const (
	word kind = iota
	yesNo
	number
	words
)

// assignments reads pairs such as tags=banks,law into the body of a PATCH.
func assignments(pairs []string, known map[string]kind) (map[string]any, error) {
	body := map[string]any{}
	for _, pair := range pairs {
		name, value, ok := strings.Cut(pair, "=")
		k, exists := known[name]
		if !ok || !exists {
			names := make([]string, 0, len(known))
			for n := range known {
				names = append(names, n)
			}
			slices.Sort(names)
			return nil, fmt.Errorf("%s: нужно имя=значение, имена: %s", pair, strings.Join(names, ", "))
		}
		value = strings.TrimSpace(value)
		switch k {
		case word:
			body[name] = value
		case words:
			body[name] = split(value)
		case number:
			n, err := strconv.Atoi(value)
			if err != nil {
				return nil, fmt.Errorf("%s: нужно число", name)
			}
			body[name] = n
		case yesNo:
			switch strings.ToLower(value) {
			case "true", "yes", "да", "1":
				body[name] = true
			case "false", "no", "нет", "0":
				body[name] = false
			default:
				return nil, fmt.Errorf("%s: нужно true или false", name)
			}
		}
	}
	return body, nil
}

func split(s string) []string {
	out := []string{}
	for part := range strings.SplitSeq(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}
