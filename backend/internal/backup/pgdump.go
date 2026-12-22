package backup

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// pgDump returns a function that writes a dump into a file.
func pgDump(env []string) func(ctx context.Context, to *os.File) error {
	return func(ctx context.Context, to *os.File) error {
		ctx, cancel := context.WithTimeout(ctx, timeLimit)
		defer cancel()
		var complaint head
		cmd := command(ctx, env)
		cmd.Stdout, cmd.Stderr = to, &complaint
		err := cmd.Run()
		switch {
		case err == nil:
			return nil
		case ctx.Err() != nil:
			return fmt.Errorf("pg_dump: %w", ctx.Err())
		}
		return fmt.Errorf("pg_dump: %w: %s", err, complaint.String())
	}
}

// command has nothing secret in its arguments: everybody on the computer can read them. The dump goes to the standard
// output, which is the file itself, so pg_dump can still go back and complete its table of contents.
func command(ctx context.Context, env []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "pg_dump", "--format=custom", "--no-password")
	cmd.Env = env
	cmd.WaitDelay = 10 * time.Second
	return cmd
}

// environment tells pg_dump where to connect. It gets nothing else of this service: there are other secrets.
func environment(db *pgconn.Config) []string {
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"PGHOST=" + db.Host,
		"PGPORT=" + strconv.Itoa(int(db.Port)),
		"PGUSER=" + db.User,
		"PGPASSWORD=" + db.Password,
		"PGDATABASE=" + db.Database,
		"PGSSLMODE=" + sslMode(db),
		"PGCONNECT_TIMEOUT=30",
	}
}

// sslMode is what the address of the database said: pgx keeps only what it made of it.
func sslMode(db *pgconn.Config) string {
	// The modes with a choice are two attempts at the same server.
	choice := len(db.Fallbacks) > 0 && db.Fallbacks[0].Host == db.Host
	switch {
	case db.TLSConfig == nil && choice:
		return "allow"
	case db.TLSConfig == nil:
		return "disable"
	case !db.TLSConfig.InsecureSkipVerify:
		return "verify-full"
	case db.TLSConfig.VerifyPeerCertificate != nil:
		return "verify-ca"
	case choice:
		return "prefer"
	}
	return "require"
}

const maxComplaint = 500

// head keeps the beginning of what is written to it.
type head struct{ data []byte }

func (h *head) Write(p []byte) (int, error) {
	h.data = append(h.data, p[:min(len(p), maxComplaint-len(h.data))]...)
	return len(p), nil
}

func (h *head) String() string {
	return strings.Join(strings.Fields(strings.ToValidUTF8(string(h.data), "")), " ")
}
