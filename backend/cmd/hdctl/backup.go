package main

import (
	"fmt"
	"time"
)

func backupNow(c *cli, _ []string) error {
	if err := c.post("/v1/jobs/backup/run", nil, nil); err != nil {
		return err
	}
	return c.done("Копия делается в фоне. Готовые: hdctl backup list")
}

func listBackups(c *cli, _ []string) error {
	var backups []struct {
		Name      string     `json:"name"`
		Size      int64      `json:"size"`
		CreatedAt *time.Time `json:"created_at"`
	}
	if err := c.get("/v1/backups", &backups); err != nil {
		return err
	}
	return c.show(func() {
		var rows [][]string
		for _, b := range backups {
			size := fmt.Sprintf("%.1f МБ", float64(b.Size)/(1<<20))
			rows = append(rows, []string{line(b.Name), size, c.time(b.CreatedAt)})
		}
		c.table([]string{"ФАЙЛ", "РАЗМЕР", "СДЕЛАНА"}, rows, "Копий ещё нет. Сделать: hdctl backup now")
	})
}
