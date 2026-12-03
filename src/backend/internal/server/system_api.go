package server

import (
	"bufio"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
)

type systemStatus struct {
	CPUCores   int           `json:"cpu_cores,omitempty"`
	CPUPercent *float64      `json:"cpu_percent,omitempty"`
	Memory     *systemMemory `json:"memory,omitempty"`
	Group      *groupMemory  `json:"group,omitempty"`
	ProcessRSS *uint64       `json:"process_rss_bytes,omitempty"`
}

type systemMemory struct {
	Total     uint64 `json:"total_bytes"`
	Available uint64 `json:"available_bytes"`
}

type groupMemory struct {
	Current   uint64  `json:"current_bytes"`
	Anonymous *uint64 `json:"anonymous_bytes,omitempty"`
	File      *uint64 `json:"file_bytes,omitempty"`
	Peak      *uint64 `json:"peak_bytes,omitempty"`
	Limit     *uint64 `json:"limit_bytes,omitempty"`
	Unlimited bool    `json:"unlimited,omitempty"`
}

func (s *Server) systemStatus(w http.ResponseWriter, r *http.Request) {
	files := os.DirFS("/")
	before := readCPU(files)
	status := systemStatus{CPUCores: before.cores, Memory: readSystemMemory(files), Group: readGroupMemory(files)}
	if rss := readMetrics(files, "proc/self/status", ":", "VmRSS")["VmRSS"]; rss != nil {
		status.ProcessRSS = new(*rss * 1024)
	}
	if before.total > 0 {
		timer := time.NewTimer(250 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-r.Context().Done():
			return
		case <-timer.C:
			status.CPUPercent = before.percentUntil(readCPU(files))
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, status)
}

type cpuCounters struct {
	total uint64
	idle  uint64
	cores int
}

func readCPU(files fs.FS) (result cpuCounters) {
	f, err := files.Open("proc/stat")
	if err != nil {
		return result
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	if !scan.Scan() {
		return result
	}
	fields := strings.Fields(scan.Text())
	if len(fields) >= 9 && fields[0] == "cpu" {
		// 前八列已包含 guest 时间。空闲与 I/O 等待都没有在使用核心。
		for i, field := range fields[1:9] {
			value, err := strconv.ParseUint(field, 10, 64)
			if err != nil {
				result.total, result.idle = 0, 0
				break
			}
			result.total += value
			if i == 3 || i == 4 {
				result.idle += value
			}
		}
	}
	for scan.Scan() {
		line := scan.Text()
		if len(line) < 4 || !strings.HasPrefix(line, "cpu") || line[3] < '0' || line[3] > '9' {
			break
		}
		result.cores++
	}
	return result
}

func (before cpuCounters) percentUntil(after cpuCounters) *float64 {
	if after.total <= before.total || after.idle < before.idle {
		return nil
	}
	total, idle := after.total-before.total, after.idle-before.idle
	if idle > total {
		return nil
	}
	return new(100 * float64(total-idle) / float64(total))
}

func readSystemMemory(files fs.FS) *systemMemory {
	metrics := readMetrics(files, "proc/meminfo", ":", "MemTotal", "MemAvailable")
	total, available := metrics["MemTotal"], metrics["MemAvailable"]
	if total == nil || available == nil || *total == 0 || *available > *total {
		return nil
	}
	return &systemMemory{Total: *total * 1024, Available: *available * 1024}
}

func readGroupMemory(files fs.FS) *groupMemory {
	groups, err := fs.ReadFile(files, "proc/self/cgroup")
	if err != nil {
		return nil
	}
	for line := range strings.SplitSeq(string(groups), "\n") {
		group, ok := strings.CutPrefix(line, "0::/")
		if !ok {
			continue
		}
		dir := path.Join("sys/fs/cgroup", strings.TrimPrefix(path.Clean("/"+group), "/"))
		if current := readMemoryValue(files, path.Join(dir, "memory.current")); current != nil {
			metrics := readMetrics(files, path.Join(dir, "memory.stat"), " ", "anon", "file")
			limit, _ := fs.ReadFile(files, path.Join(dir, "memory.max"))
			return &groupMemory{
				Current: *current, Anonymous: metrics["anon"], File: metrics["file"],
				Peak:  readMemoryValue(files, path.Join(dir, "memory.peak")),
				Limit: parseMemoryValue(string(limit)), Unlimited: strings.TrimSpace(string(limit)) == "max",
			}
		}
		return nil
	}
	return nil
}

func readMetrics(files fs.FS, name, separator string, keys ...string) map[string]*uint64 {
	values := make(map[string]*uint64, len(keys))
	f, err := files.Open(name)
	if err != nil {
		return values
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		key, raw, ok := strings.Cut(scan.Text(), separator)
		if !ok {
			continue
		}
		for _, wanted := range keys {
			if key == wanted {
				value, _, _ := strings.Cut(strings.TrimSpace(raw), " ")
				values[key] = parseMemoryValue(value)
				break
			}
		}
		if len(values) == len(keys) {
			break
		}
	}
	return values
}

func readMemoryValue(files fs.FS, name string) *uint64 {
	data, err := fs.ReadFile(files, name)
	if err != nil {
		return nil
	}
	return parseMemoryValue(string(data))
}

func parseMemoryValue(raw string) *uint64 {
	value, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return nil
	}
	return &value
}
