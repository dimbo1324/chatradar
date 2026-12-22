package platform

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What the machine a service runs on can do (Q71): a worker sizes its work from this, and
// every value can be set by hand when detection is wrong (HOMEDECK_CPUS, HOMEDECK_MEMORY_MB,
// HOMEDECK_GPU = auto | none | <name>:<MB>, HOMEDECK_LOCAL_MODEL = on).

// GPU is an NVIDIA card.
type GPU struct {
	Name     string `json:"name"`
	MemoryMB uint64 `json:"memory_mb"`
}

// Machine describes this computer.
type Machine struct {
	CPUs     int     `json:"cpus"`
	MemoryMB *uint64 `json:"memory_mb"`
	GPU      *GPU    `json:"gpu"`
	// LocalModel says Ollama serves beside the services. Without it, a local_only chat is
	// never given to a model at all.
	LocalModel bool `json:"local_model"`
}

// WorkerThreads is the threads for a CPU-heavy worker, leaving keep for everything else.
func (m Machine) WorkerThreads(keep int) int { return max(m.CPUs-keep, 1) }

// GPUMemoryMB is the card's memory, 0 without a card.
func (m Machine) GPUMemoryMB() uint64 {
	if m.GPU == nil {
		return 0
	}

	return m.GPU.MemoryMB
}

// CurrentMachine is this machine, detected once.
var CurrentMachine = sync.OnceValue(detectMachine)

func detectMachine() Machine {
	set := func(name string) string { return strings.TrimSpace(os.Getenv(name)) }
	machine := Machine{CPUs: runtime.NumCPU(), LocalModel: set("HOMEDECK_LOCAL_MODEL") == "on"}
	if cpus, err := strconv.Atoi(set("HOMEDECK_CPUS")); err == nil && cpus > 0 {
		machine.CPUs = cpus
	}
	if memory, err := strconv.ParseUint(set("HOMEDECK_MEMORY_MB"), 10, 64); err == nil {
		machine.MemoryMB = &memory
	} else {
		machine.MemoryMB = systemMemoryMB()
	}
	switch declared := set("HOMEDECK_GPU"); declared {
	case "", "auto":
		machine.GPU = nvidiaSMI()
	case "none":
	default:
		machine.GPU = parseGPU(declared)
	}

	return machine
}

// parseGPU reads `<name>,<MB>` as nvidia-smi prints it, or `<name>:<MB>`.
func parseGPU(line string) *GPU {
	split := strings.LastIndexAny(line, ":,")
	if split < 0 {
		return nil
	}
	name := strings.TrimSpace(line[:split])
	memory, err := strconv.ParseUint(strings.TrimSpace(line[split+1:]), 10, 64)
	if err != nil || name == "" || memory == 0 {
		return nil
	}

	return &GPU{Name: name, MemoryMB: memory}
}

// systemMemoryMB is the container's limit (cgroup v2), else the machine's memory (Linux).
func systemMemoryMB() *uint64 {
	if text, err := os.ReadFile("/sys/fs/cgroup/memory.max"); err == nil {
		if bytes, err := strconv.ParseUint(strings.TrimSpace(string(text)), 10, 64); err == nil {
			megabytes := bytes / (1024 * 1024)

			return &megabytes
		}
	}
	text, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return nil
	}
	for line := range strings.Lines(string(text)) {
		rest, found := strings.CutPrefix(line, "MemTotal:")
		if !found {
			continue
		}
		rest = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "kB"))
		kib, err := strconv.ParseUint(rest, 10, 64)
		if err != nil {
			return nil
		}
		megabytes := kib / 1024

		return &megabytes
	}

	return nil
}

func nvidiaSMI() *GPU {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "nvidia-smi",
		"--query-gpu=name,memory.total", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return nil
	}
	for line := range strings.Lines(string(output)) {
		if gpu := parseGPU(line); gpu != nil {
			return gpu
		}
	}

	return nil
}
