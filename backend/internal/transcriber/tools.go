package transcriber

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Running ffmpeg, ffprobe and the engine. Their output is never logged: it may hold speech.

var errCancelled = errors.New("cancelled")

// run waits for a tool; a cancelled context or the timeout kills it.
func run(ctx context.Context, timeout time.Duration, program string, args ...string) error {
	limited, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := exec.CommandContext(limited, program, args...).Run()
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return errCancelled
	case limited.Err() != nil:
		return errors.New("it timed out")
	default:
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return fmt.Errorf("it exited with code %d", exit.ExitCode())
		}

		return fmt.Errorf("it could not start: %w", err)
	}
}

// probeDuration is nil when ffprobe cannot tell.
func probeDuration(ctx context.Context, config EngineConfig, source string) *float64 {
	limited, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	output, err := exec.CommandContext(limited, config.FFprobe, "-v", "error", "-select_streams", "a",
		"-show_entries", "format=duration:stream=index", "-of", "json", source).Output()
	if err != nil {
		return nil
	}
	var probe struct {
		Format struct {
			Duration json.RawMessage `json:"duration"`
		} `json:"format"`
	}
	text := string(output)
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end < start || json.Unmarshal([]byte(text[start:end+1]), &probe) != nil {
		return nil
	}
	raw := strings.TrimSpace(strings.Trim(string(probe.Format.Duration), `"`))
	seconds, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsInf(seconds, 0) || math.IsNaN(seconds) || seconds < 0 {
		return nil
	}

	return &seconds
}

// toWav makes what the engine reads: 16 kHz mono PCM.
func toWav(ctx context.Context, config EngineConfig, source, target string) error {
	err := run(ctx, toolTimeout, config.FFmpeg, "-nostdin", "-v", "error", "-y", "-i", source,
		"-map", "0:a:0", "-vn", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", target)
	if err == nil || errors.Is(err, errCancelled) {
		return err
	}

	return fmt.Errorf("the recording could not be converted: ffmpeg: %w", err)
}

type transcript struct {
	text string
	lang string
}

func engineTimeout(duration *float64) time.Duration {
	if duration == nil {
		return engineMinTimeout
	}
	seconds := min(max(*duration*2+300, 0), 1e6)

	return min(max(time.Duration(seconds*float64(time.Second)), engineMinTimeout), engineMaxTimeout)
}

func transcribe(
	ctx context.Context, config EngineConfig, model choice, wav, work string, duration *float64,
) (transcript, error) {
	base := filepath.Join(work, "result")
	err := run(ctx, engineTimeout(duration), config.CrispASR,
		"--backend", model.backend, "-m", model.path(config), "-f", wav, "-l", model.language,
		"-t", strconv.Itoa(config.Threads), "--vad", "-vm", filepath.Join(config.ModelsDir, config.VADModel),
		"-pp", "-ojf", "-of", base)
	if errors.Is(err, errCancelled) {
		return transcript{}, err
	}
	if err != nil {
		return transcript{}, fmt.Errorf("the engine failed: %w", err)
	}
	data, err := os.ReadFile(base + ".json")
	if err != nil {
		return transcript{}, errUnreadableResult
	}

	return parseResult(data)
}

var errUnreadableResult = errors.New("the engine's result could not be read")

func parseResult(data []byte) (transcript, error) {
	var result struct {
		Transcription []struct {
			Text string `json:"text"`
		} `json:"transcription"`
		Result struct {
			Language string `json:"language"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &result); err != nil || result.Transcription == nil {
		return transcript{}, errUnreadableResult
	}
	var words []string
	for _, segment := range result.Transcription {
		words = append(words, strings.Fields(segment.Text)...)
	}

	return transcript{
		text: strings.ReplaceAll(strings.Join(words, " "), "\x00", ""),
		lang: strings.ToLower(strings.TrimSpace(result.Result.Language)),
	}, nil
}
