package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

type event struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Data      any    `json:"data"`
}

func (a *API) websocket(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("mc_panel_session")
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	a.mu.Lock()
	expiry, ok := a.sessions[cookie.Value]
	a.mu.Unlock()
	if !ok || time.Now().After(expiry) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	upgrader := websocket.Upgrader{ReadBufferSize: 1024, WriteBufferSize: 4096, CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true
		}
		host := strings.TrimPrefix(strings.TrimPrefix(origin, "https://"), "http://")
		return host == r.Host || host == "localhost:5173" || host == "127.0.0.1:5173"
	}}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	a.wsMu.Lock()
	a.clients[conn] = struct{}{}
	a.wsMu.Unlock()
	a.mu.Lock()
	running := a.cmd != nil && a.cmd.Process != nil
	pid := 0
	uptime := int64(0)
	if running {
		pid = a.cmd.Process.Pid
		uptime = int64(time.Since(a.started).Seconds())
	}
	a.mu.Unlock()
	if err := conn.WriteJSON(event{Type: "server.status", Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Data: map[string]any{"running": running, "pid": pid, "uptime_seconds": uptime}}); err != nil {
		return
	}
	defer func() { a.wsMu.Lock(); delete(a.clients, conn); a.wsMu.Unlock(); conn.Close() }()
	conn.SetReadLimit(1024)
	for {
		if _, _, err = conn.ReadMessage(); err != nil {
			return
		}
	}
}
func (a *API) broadcast(kind string, data any) {
	ev := event{Type: kind, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Data: data}
	a.wsMu.Lock()
	defer a.wsMu.Unlock()
	for c := range a.clients {
		_ = c.SetWriteDeadline(time.Now().Add(2 * time.Second))
		if err := c.WriteJSON(ev); err != nil {
			_ = c.Close()
			delete(a.clients, c)
		}
	}
}
