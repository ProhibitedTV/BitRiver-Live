package main

import (
	"fmt"
	"maps"
	"runtime"
	"strconv"
	"strings"
)

const gib = 1 << 30

type hardwareProfile struct {
	Source      string `json:"source"`
	CPUs        int    `json:"cpus"`
	MemoryBytes uint64 `json:"memory_bytes"`
	Name        string `json:"profile"`
	Ladder      string `json:"transcode_ladder"`
	DBMin       int    `json:"postgres_min_conns"`
	DBMax       int    `json:"postgres_max_conns"`
}

// Prefer the engine's allocation, which may be smaller than the host on
// Docker Desktop. Never mix the host's RAM with the engine's CPU count.
func recommendHardware() hardwareProfile {
	output, err := doctorCommandOutput("docker", "info", "--format", "{{.NCPU}} {{.MemTotal}}")
	if err == nil {
		fields := strings.Fields(output)
		if len(fields) == 2 {
			cpus, cpuErr := strconv.Atoi(fields[0])
			memory, memoryErr := strconv.ParseUint(fields[1], 10, 64)
			if cpuErr == nil && memoryErr == nil && cpus > 0 && memory > 0 {
				return sizeHardware("docker", cpus, memory)
			}
		}
	}
	memory, _ := detectTotalMemoryBytes()
	return sizeHardware("host", runtime.NumCPU(), memory)
}

// These are starting points for software encoding, not throughput estimates.
func sizeHardware(source string, cpus int, memory uint64) hardwareProfile {
	p := hardwareProfile{Source: source, CPUs: cpus, MemoryBytes: memory}
	switch {
	case cpus >= 8 && memory >= 16*gib:
		p.Name, p.Ladder, p.DBMin, p.DBMax = "full", "1080p:6000,720p:4000,480p:2500", 5, 15
	case cpus >= 6 && memory >= 12*gib:
		p.Name, p.Ladder, p.DBMin, p.DBMax = "balanced", "720p:3200,480p:1500", 3, 12
	default:
		p.Name, p.Ladder, p.DBMin, p.DBMax = "light", "720p:2800", 2, 8
	}
	return p
}

const (
	videoLadderKey = "BITRIVER_TRANSCODE_LADDER"
	poolMinKey     = "BITRIVER_LIVE_POSTGRES_MIN_CONNS"
	poolMaxKey     = "BITRIVER_LIVE_POSTGRES_MAX_CONNS"
)

// Only size a new file or an untouched copy of the example. An empty ladder
// in an installed file is itself a valid choice (the built-in ladder).
func firstRunHardware(template []templateLine, existing map[string]string) *hardwareProfile {
	defaults := make(map[string]string)
	for _, line := range template {
		if line.Key != "" {
			defaults[line.Key] = line.Value
		}
	}
	if len(existing) != 0 && !maps.Equal(existing, defaults) {
		return nil
	}
	// Keep custom templates authoritative, including a customized pool pair.
	ladder, ok := defaults[videoLadderKey]
	if !ok || ladder != "" || defaults[poolMinKey] != "5" || defaults[poolMaxKey] != "15" {
		return nil
	}
	p := recommendHardware()
	existing[videoLadderKey] = p.Ladder
	existing[poolMinKey] = strconv.Itoa(p.DBMin)
	existing[poolMaxKey] = strconv.Itoa(p.DBMax)
	return &p
}

func (p hardwareProfile) summary() string {
	memory := "RAM unknown"
	if p.MemoryBytes > 0 {
		memory = fmt.Sprintf("%.1f GiB RAM", float64(p.MemoryBytes)/gib)
	}
	source := "Docker"
	if p.Source == "host" {
		source = "host estimate, Docker capacity unavailable"
	}
	return fmt.Sprintf("%s (%s, %d CPUs, %s) | video %s (kbps) | PostgreSQL %d-%d connections",
		p.Name, source, p.CPUs, memory, p.Ladder, p.DBMin, p.DBMax)
}
