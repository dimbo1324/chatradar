package api

import (
	"errors"
	"net/http"

	"github.com/dimbo1324/chatradar/backend/internal/backup"
	"github.com/dimbo1324/chatradar/backend/internal/web"
)

func (s *Server) listBackups(_ *http.Request) (any, error) {
	files, err := s.backups.List()
	if err != nil && !errors.Is(err, backup.ErrOff) {
		s.log.Error("backups were not listed", "error", err)
		return nil, web.Unavailable("папка с резервными копиями недоступна, подробности в журнале control-api")
	}
	return files, err
}
