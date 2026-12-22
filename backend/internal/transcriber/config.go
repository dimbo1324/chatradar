// Package transcriber turns voice messages, round videos and audio into text with a local
// engine (spec F-TR). Long recordings wait for the night window; the GPU lock lets one heavy
// model run at a time.
package transcriber

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"homedeck-server/backend/internal/platform"
)

const (
	keepThreads      = 2
	defaultGeneral   = "ggml-large-v3-turbo-q5_0.bin"
	toolTimeout      = 10 * time.Minute
	probeTimeout     = time.Minute
	engineMinTimeout = 10 * time.Minute
	engineMaxTimeout = 3 * time.Hour
)

// EngineConfig is where the tools and models are.
type EngineConfig struct {
	CrispASR, FFmpeg, FFprobe             string
	ModelsDir                             string
	RussianModel, GeneralModel, VADModel  string
	Threads                               int
	TempDir                               string
}

func variable(name, fallback string) string {
	if value := os.Getenv(name); strings.TrimSpace(value) != "" {
		return value
	}

	return fallback
}

// EngineConfigFromEnv reads the engine's settings.
func EngineConfigFromEnv(modelsDir string) (EngineConfig, error) {
	ffmpeg := variable("FFMPEG_BIN", "/usr/bin/ffmpeg")
	probeName := "ffprobe"
	if runtime.GOOS == "windows" {
		probeName = "ffprobe.exe"
	}
	threads := platform.CurrentMachine().WorkerThreads(keepThreads)
	if value := strings.TrimSpace(os.Getenv("TRANSCRIBER_THREADS")); value != "" {
		parsed, err := strconv.ParseUint(value, 10, 32)
		if err != nil {
			return EngineConfig{}, errors.New("TRANSCRIBER_THREADS is not a number")
		}
		threads = int(parsed)
	}
	if threads == 0 {
		return EngineConfig{}, errors.New("TRANSCRIBER_THREADS must be at least 1")
	}

	return EngineConfig{
		CrispASR:     variable("CRISPASR_BIN", "/opt/crispasr/crispasr"),
		FFmpeg:       ffmpeg,
		FFprobe:      variable("FFPROBE_BIN", filepath.Join(filepath.Dir(ffmpeg), probeName)),
		ModelsDir:    modelsDir,
		RussianModel: variable("TRANSCRIBER_MODEL_RU", "gigaam-multilingual-v2-e2e-rnnt-q8_0.gguf"),
		GeneralModel: variable("TRANSCRIBER_MODEL_GENERAL", defaultGeneral),
		VADModel:     variable("TRANSCRIBER_VAD_MODEL", "ggml-silero-v6.2.0.bin"),
		Threads:      threads,
		TempDir:      variable("TRANSCRIBER_TMP_DIR", os.TempDir()),
	}, nil
}

// choice is which model hears a recording.
type choice struct{ backend, file, language string }

func (c choice) modelName() string { return strings.TrimSuffix(filepath.Base(c.file), filepath.Ext(c.file)) }

func (c choice) path(config EngineConfig) string { return filepath.Join(config.ModelsDir, c.file) }

// languageCode reads `ru`, `ru-RU` or `es_419`; "" for anything else.
func languageCode(hint string) string {
	parts := strings.FieldsFunc(strings.ToLower(strings.TrimSpace(hint)), func(char rune) bool {
		return char == '-' || char == '_'
	})
	letters := func(text string) bool { return len(text) == 2 && strings.Trim(text, "abcdefghijklmnopqrstuvwxyz") == "" }
	if len(parts) == 0 || len(parts) > 2 || !letters(parts[0]) {
		return ""
	}
	if len(parts) == 2 && !letters(parts[1]) && !(len(parts[1]) == 3 && strings.Trim(parts[1], "0123456789") == "") {
		return ""
	}

	return parts[0]
}

func choose(hint string, config EngineConfig) choice {
	switch code := languageCode(hint); code {
	case "ru":
		return choice{"gigaam-mlv2", config.RussianModel, code}
	case "":
		return choice{"whisper", config.GeneralModel, "auto"}
	default:
		return choice{"whisper", config.GeneralModel, code}
	}
}
