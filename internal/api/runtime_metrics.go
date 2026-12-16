package api

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type sessionLogSummary struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
	Running  bool   `json:"running"`
}

var paperTPSPattern = regexp.MustCompile(`(?i)TPS from last 1m,\s*5m,\s*15m:\s*([0-9]+(?:\.[0-9]+)?),\s*([0-9]+(?:\.[0-9]+)?),\s*([0-9]+(?:\.[0-9]+)?)`)

func (a *API) updateTPSFromLine(line string) {
	match := paperTPSPattern.FindStringSubmatch(line)
	if len(match) != 4 {
		return
	}
	var values [3]float64
	for i := range values {
		if _, err := fmt.Sscanf(match[i+1], "%f", &values[i]); err != nil {
			return
		}
	}
	a.mu.Lock()
	serverID := a.cfg.ActiveServerID
	a.mu.Unlock()
	a.tpsMu.Lock()
	a.tpsServerID = serverID
	a.tpsValues = values
	a.tpsUpdatedAt = time.Now()
	a.tpsMu.Unlock()
}

func (a *API) resetTPS(serverID string) {
	a.tpsMu.Lock()
	a.tpsServerID = serverID
	a.tpsValues = [3]float64{}
	a.tpsUpdatedAt = time.Time{}
	a.tpsMu.Unlock()
}

func (a *API) sessionLogsDir() string {
	if a.configPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.configPath), "logs")
}

func (a *API) beginConsoleSession(serverID, serverName string) {
	a.sessionMu.Lock()
	defer a.sessionMu.Unlock()
	dir := a.sessionLogsDir()
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		fmt.Printf("[mc-panel] could not create session log folder: %v\n", err)
		return
	}
	started := time.Now().UTC()
	filename := fmt.Sprintf("%s_%s_to-running.log", serverSlug(serverName), started.Format("20060102-150405.000000000Z"))
	path := filepath.Join(dir, filename)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		fmt.Printf("[mc-panel] could not create server session log: %v\n", err)
		return
	}
	_, writeErr := fmt.Fprintf(file, "MC Panel server session\nServer: %s (%s)\nStarted: %s\n\n", serverName, serverID, started.Format(time.RFC3339))
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(path)
		if writeErr != nil {
			fmt.Printf("[mc-panel] could not write server session log: %v\n", writeErr)
		} else {
			fmt.Printf("[mc-panel] could not close server session log: %v\n", closeErr)
		}
		return
	}
	a.sessionLogPath = path
	a.resetTPS(serverID)
}

func (a *API) appendSessionLogLocked(entry ConsoleLog) {
	if a.sessionLogPath == "" {
		return
	}
	file, err := os.OpenFile(a.sessionLogPath, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		fmt.Printf("[mc-panel] could not append server session log: %v\n", err)
		return
	}
	server := ""
	if entry.ServerName != "" {
		server = " [" + entry.ServerName + "]"
	}
	_, writeErr := fmt.Fprintf(file, "[%s] [%s]%s %s\n", entry.Timestamp, strings.ToUpper(entry.Level), server, entry.Message)
	closeErr := file.Close()
	if writeErr != nil {
		fmt.Printf("[mc-panel] could not append server session log: %v\n", writeErr)
	} else if closeErr != nil {
		fmt.Printf("[mc-panel] could not close server session log: %v\n", closeErr)
	}
}

func (a *API) endConsoleSession() {
	a.sessionMu.Lock()
	defer a.sessionMu.Unlock()
	path := a.sessionLogPath
	a.sessionLogPath = ""
	if path == "" {
		return
	}
	name := filepath.Base(path)
	finalName := strings.TrimSuffix(name, "_to-running.log") + "_to_" + time.Now().UTC().Format("20060102-150405.000000000Z") + ".log"
	if err := os.Rename(path, filepath.Join(filepath.Dir(path), finalName)); err != nil {
		fmt.Printf("[mc-panel] could not finalize server session log: %v\n", err)
	}
	a.resetTPS("")
}

func (a *API) sessionLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		fail(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed")
		return
	}
	dir := a.sessionLogsDir()
	if dir == "" {
		ok(w, []sessionLogSummary{})
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			ok(w, []sessionLogSummary{})
			return
		}
		fail(w, http.StatusInternalServerError, "LOG_LIST_FAILED", err.Error())
		return
	}
	out := make([]sessionLogSummary, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !strings.HasSuffix(strings.ToLower(entry.Name()), ".log") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		out = append(out, sessionLogSummary{Name: entry.Name(), Size: info.Size(), Modified: info.ModTime().UTC().Format(time.RFC3339), Running: strings.HasSuffix(entry.Name(), "_to-running.log")})
	}
	ok(w, out)
}

func (a *API) downloadSessionLog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		fail(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed")
		return
	}
	name := r.URL.Query().Get("name")
	if name == "" || filepath.Base(name) != name || !strings.HasSuffix(strings.ToLower(name), ".log") {
		fail(w, http.StatusBadRequest, "INVALID_LOG_NAME", "Invalid session log name")
		return
	}
	path := filepath.Join(a.sessionLogsDir(), name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		fail(w, http.StatusNotFound, "LOG_NOT_FOUND", "Session log not found")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	http.ServeFile(w, r, path)
}
