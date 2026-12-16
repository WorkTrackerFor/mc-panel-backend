package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type ConsoleLog struct {
	Timestamp  string `json:"timestamp"`
	Level      string `json:"level"`
	Message    string `json:"message"`
	ServerID   string `json:"server_id,omitempty"`
	ServerName string `json:"server_name,omitempty"`
}

func (a *API) loadConsoleHistory() {
	if a.logPath == "" {
		return
	}
	f, err := os.Open(a.logPath)
	if err != nil {
		return
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 16<<20)
	for scanner.Scan() {
		var entry ConsoleLog
		if json.Unmarshal(scanner.Bytes(), &entry) != nil || entry.Message == "" {
			continue
		}
		a.consoleLogs = append(a.consoleLogs, entry)
	}
}

func (a *API) recordConsoleLog(level, message string) {
	a.mu.Lock()
	entry := ConsoleLog{Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Level: level, Message: message, ServerID: a.cfg.ActiveServerID}
	for _, profile := range a.cfg.Servers {
		if profile.ID == entry.ServerID {
			entry.ServerName = profile.Name
			break
		}
	}
	a.mu.Unlock()
	a.storeConsoleLog(entry, true)
}

func (a *API) storeConsoleLog(entry ConsoleLog, broadcast bool) {
	a.logMu.Lock()
	a.consoleLogs = append(a.consoleLogs, entry)
	if a.logPath != "" {
		if err := a.appendConsoleLogLocked(entry); err != nil {
			fmt.Printf("[mc-panel] could not persist console log: %v\n", err)
		}
	}
	a.sessionMu.Lock()
	a.appendSessionLogLocked(entry)
	a.sessionMu.Unlock()
	a.logMu.Unlock()
	if broadcast {
		a.broadcast("console.log", entry)
	}
}

func (a *API) appendConsoleLogLocked(entry ConsoleLog) error {
	if err := os.MkdirAll(filepath.Dir(a.logPath), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(a.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	encodeErr := json.NewEncoder(f).Encode(entry)
	closeErr := f.Close()
	if encodeErr != nil {
		return encodeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return nil
}

func (a *API) serverLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		fail(w, 405, "METHOD_NOT_ALLOWED", "Method not allowed")
		return
	}
	limit := 0 // No limit by default: the history view returns every stored entry.
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			fail(w, 400, "INVALID_LIMIT", "Limit must be a positive integer")
			return
		}
		limit = parsed
	}
	offset := 0
	if raw := r.URL.Query().Get("offset"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			fail(w, 400, "INVALID_OFFSET", "Offset must be a non-negative integer")
			return
		}
		offset = parsed
	}
	a.logMu.Lock()
	start := offset
	if start > len(a.consoleLogs) {
		start = len(a.consoleLogs)
	}
	end := len(a.consoleLogs)
	if limit > 0 && limit < end-start {
		end = start + limit
	}
	out := append([]ConsoleLog{}, a.consoleLogs[start:end]...)
	a.logMu.Unlock()
	ok(w, out)
}
