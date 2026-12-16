package api

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type minecraftLogFile struct {
	path string
	info os.FileInfo
}

var minecraftClockPattern = regexp.MustCompile(`^\[(\d{2}:\d{2}:\d{2})\]`)

func listMinecraftLogFiles(serverDir string) []minecraftLogFile {
	logsDir := filepath.Join(serverDir, "logs")
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		return nil
	}
	files := make([]minecraftLogFile, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if name != "latest.log" && !strings.HasSuffix(name, ".log") && !strings.HasSuffix(name, ".log.gz") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, minecraftLogFile{path: filepath.Join(logsDir, name), info: info})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
	return files
}

func scanMinecraftLogFile(file minecraftLogFile, visit func(string, time.Time)) error {
	f, err := os.Open(file.path)
	if err != nil {
		return err
	}
	defer f.Close()

	var reader io.Reader = f
	var compressed *gzip.Reader
	if strings.HasSuffix(file.path, ".gz") {
		compressed, err = gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer compressed.Close()
		reader = compressed
	}

	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 2<<20)
	for scanner.Scan() {
		line := scanner.Text()
		if line != "" {
			visit(line, minecraftLogTimestamp(file, line))
		}
	}
	return scanner.Err()
}

func minecraftLogTimestamp(file minecraftLogFile, line string) time.Time {
	base := file.info.ModTime().In(time.Local)
	name := filepath.Base(file.path)
	if strings.HasSuffix(name, ".log.gz") {
		name = strings.TrimSuffix(name, ".log.gz")
	} else {
		name = strings.TrimSuffix(name, ".log")
	}
	if len(name) >= len("2006-01-02") {
		if date, err := time.ParseInLocation("2006-01-02", name[:len("2006-01-02")], time.Local); err == nil {
			base = date
		}
	}
	match := minecraftClockPattern.FindStringSubmatch(line)
	if len(match) != 2 {
		return base
	}
	clock, err := time.ParseInLocation("15:04:05", match[1], time.Local)
	if err != nil {
		return base
	}
	return time.Date(base.Year(), base.Month(), base.Day(), clock.Hour(), clock.Minute(), clock.Second(), 0, time.Local)
}

func classifyMinecraftLogLine(line string) string {
	lower := strings.ToLower(line)
	if strings.Contains(lower, "fatal") || strings.Contains(lower, "error") || strings.Contains(lower, "exception") || strings.Contains(lower, "failed") {
		return "error"
	}
	if strings.Contains(lower, "warn") {
		return "warning"
	}
	return "info"
}

// importMinecraftConsoleHistory backfills pre-panel Minecraft logs once they
// are found, then imports only lines not already present in the panel history.
func (a *API) importMinecraftConsoleHistory() {
	a.mu.Lock()
	profiles := cloneServerProfiles(a.cfg.Servers)
	activeID := a.cfg.ActiveServerID
	if len(profiles) == 0 && a.cfg.ServerDir != "" {
		profiles = []ServerProfile{{ID: activeID, Name: filepath.Base(a.cfg.ServerDir), ServerDir: a.cfg.ServerDir}}
	}
	a.mu.Unlock()
	if len(profiles) == 0 {
		return
	}

	a.logMu.Lock()
	known := make(map[string]struct{}, len(a.consoleLogs))
	for _, entry := range a.consoleLogs {
		known[entry.ServerID+"\x00"+entry.Message] = struct{}{}
		if entry.ServerID == "" && entry.Message != "" {
			known["\x00"+entry.Message] = struct{}{}
		}
	}
	a.logMu.Unlock()

	imported := make([]ConsoleLog, 0)
	for _, profile := range profiles {
		for _, file := range listMinecraftLogFiles(profile.ServerDir) {
			err := scanMinecraftLogFile(file, func(line string, timestamp time.Time) {
				key := profile.ID + "\x00" + line
				if _, exists := known[key]; exists {
					return
				}
				if profile.ID == activeID {
					if _, exists := known["\x00"+line]; exists {
						return
					}
				}
				known[key] = struct{}{}
				imported = append(imported, ConsoleLog{
					Timestamp:  timestamp.UTC().Format(time.RFC3339Nano),
					Level:      classifyMinecraftLogLine(line),
					Message:    line,
					ServerID:   profile.ID,
					ServerName: profile.Name,
				})
			})
			if err != nil {
				fmt.Printf("[mc-panel] could not import Minecraft log %s: %v\n", file.path, err)
			}
		}
	}
	if len(imported) == 0 {
		return
	}

	a.logMu.Lock()
	a.consoleLogs = append(a.consoleLogs, imported...)
	if a.logPath != "" {
		if err := os.MkdirAll(filepath.Dir(a.logPath), 0700); err != nil {
			fmt.Printf("[mc-panel] could not persist imported console history: %v\n", err)
		} else if f, err := os.OpenFile(a.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err != nil {
			fmt.Printf("[mc-panel] could not persist imported console history: %v\n", err)
		} else {
			writer := bufio.NewWriter(f)
			encoder := json.NewEncoder(writer)
			for _, entry := range imported {
				if err := encoder.Encode(entry); err != nil {
					fmt.Printf("[mc-panel] could not persist imported console history: %v\n", err)
					break
				}
			}
			if err := writer.Flush(); err != nil {
				fmt.Printf("[mc-panel] could not persist imported console history: %v\n", err)
			}
			if err := f.Close(); err != nil {
				fmt.Printf("[mc-panel] could not close imported console history: %v\n", err)
			}
		}
	}
	a.logMu.Unlock()
}

func serverLogMessage(line string) string {
	if at := strings.LastIndex(line, "]:"); at >= 0 {
		return strings.TrimSpace(line[at+2:])
	}
	return strings.TrimSpace(line)
}
