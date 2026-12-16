//go:build !linux

package stats

import "fmt"

type Snapshot struct {
	MinecraftCPUPercent *float64 `json:"minecraft_cpu_percent"`
	MinecraftRAMBytes   uint64   `json:"minecraft_ram_bytes"`
	SystemCPUPercent    *float64 `json:"system_cpu_percent"`
	SystemRAMBytes      uint64   `json:"system_ram_bytes"`
	AvailableRAMBytes   uint64   `json:"available_ram_bytes"`
	PanelRAMBytes       uint64   `json:"panel_ram_bytes"`
	PanelCPUPercent     *float64 `json:"panel_cpu_percent"`
}

func Collect(pid int) (Snapshot, error) {
	return Snapshot{}, fmt.Errorf("Linux /proc statistics are unavailable on this platform")
}
