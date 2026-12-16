//go:build linux

package stats

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

type Snapshot struct {
	MinecraftCPUPercent *float64 `json:"minecraft_cpu_percent"`
	MinecraftRAMBytes   uint64   `json:"minecraft_ram_bytes"`
	SystemCPUPercent    *float64 `json:"system_cpu_percent"`
	SystemRAMBytes      uint64   `json:"system_ram_bytes"`
	AvailableRAMBytes   uint64   `json:"available_ram_bytes"`
	PanelRAMBytes       uint64   `json:"panel_ram_bytes"`
	PanelCPUPercent     *float64 `json:"panel_cpu_percent"`
}
type counter struct{ total, idle uint64 }

var mu sync.Mutex
var previousSystem counter
var previousProc = map[int]uint64{}

func Collect(pid int) (Snapshot, error) {
	var s Snapshot
	sys, e := readCPU("/proc/stat")
	if e != nil {
		return s, e
	}
	totalDelta := uint64(0)
	idleDelta := uint64(0)
	mu.Lock()
	if sys.total > previousSystem.total {
		totalDelta = sys.total - previousSystem.total
		idleDelta = sys.idle - previousSystem.idle
	}
	previousSystem = sys
	mu.Unlock()
	if totalDelta > 0 {
		v := float64(totalDelta-idleDelta) / float64(totalDelta) * 100
		s.SystemCPUPercent = &v
	}
	b, e := os.ReadFile("/proc/meminfo")
	if e != nil {
		return s, e
	}
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		n, er := strconv.ParseUint(fields[1], 10, 64)
		if er != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			s.SystemRAMBytes = n * 1024
		case "MemAvailable:":
			s.AvailableRAMBytes = n * 1024
		}
	}
	pages, e := readRSS(os.Getpid())
	if e == nil {
		s.PanelRAMBytes = pages * uint64(os.Getpagesize())
	}
	panelCPU, err := readProcTicks(os.Getpid())
	if err == nil {
		s.PanelCPUPercent = percentDelta(os.Getpid(), panelCPU, totalDelta)
	}
	if pid > 0 {
		pages, e := readRSS(pid)
		if e == nil {
			s.MinecraftRAMBytes = pages * uint64(os.Getpagesize())
		}
		ticks, e := readProcTicks(pid)
		if e == nil {
			s.MinecraftCPUPercent = percentDelta(pid, ticks, totalDelta)
		}
	}
	return s, nil
}
func percentDelta(pid int, ticks, total uint64) *float64 {
	mu.Lock()
	prev, ok := previousProc[pid]
	previousProc[pid] = ticks
	mu.Unlock()
	if !ok || total == 0 || ticks < prev {
		return nil
	}
	v := float64(ticks-prev) / float64(total) * float64(runtime.NumCPU()) * 100
	return &v
}
func readCPU(path string) (counter, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return counter{}, e
	}
	line := strings.SplitN(string(b), "\n", 2)[0]
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return counter{}, fmt.Errorf("invalid /proc/stat")
	}
	var c counter
	for i, x := range f[1:] {
		n, er := strconv.ParseUint(x, 10, 64)
		if er != nil {
			return c, er
		}
		c.total += n
		if i == 3 || i == 4 {
			c.idle += n
		}
	}
	return c, nil
}
func readRSS(pid int) (uint64, error) {
	b, e := os.ReadFile(fmt.Sprintf("/proc/%d/statm", pid))
	if e != nil {
		return 0, e
	}
	f := strings.Fields(string(b))
	if len(f) < 2 {
		return 0, fmt.Errorf("invalid statm")
	}
	return strconv.ParseUint(f[1], 10, 64)
}
func readProcTicks(pid int) (uint64, error) {
	b, e := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if e != nil {
		return 0, e
	}
	s := string(b)
	i := strings.LastIndex(s, ") ")
	if i < 0 {
		return 0, fmt.Errorf("invalid process stat")
	}
	f := strings.Fields(s[i+2:])
	if len(f) < 13 {
		return 0, fmt.Errorf("invalid process stat fields")
	}
	u, e := strconv.ParseUint(f[11], 10, 64)
	if e != nil {
		return 0, e
	}
	v, e := strconv.ParseUint(f[12], 10, 64)
	return u + v, e
}
