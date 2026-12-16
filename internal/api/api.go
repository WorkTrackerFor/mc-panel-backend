package api

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"mc-panel-backend/internal/auth"
	"mc-panel-backend/internal/stats"
	"mc-panel-backend/internal/webui"
)

type envelope struct {
	Success bool      `json:"success"`
	Data    any       `json:"data,omitempty"`
	Error   *apiError `json:"error,omitempty"`
}
type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
type Config struct {
	ServerDir      string          `json:"server_dir"`
	Java           string          `json:"java"`
	Jar            string          `json:"jar"`
	JVMArgs        []string        `json:"jvm_args"`
	PasswordHash   string          `json:"password_hash"`
	Bind           string          `json:"bind"`
	Servers        []ServerProfile `json:"servers,omitempty"`
	ActiveServerID string          `json:"active_server_id,omitempty"`
	ServersRoot    string          `json:"servers_root,omitempty"`
}
type loginFailure struct {
	count int
	since time.Time
}
type API struct {
	mu             sync.Mutex
	cfg            Config
	cmd            *exec.Cmd
	stdin          io.WriteCloser
	started        time.Time
	sessions       map[string]time.Time
	csrfTokens     map[string]string
	wsMu           sync.Mutex
	backupMu       sync.Mutex
	clients        map[*websocket.Conn]struct{}
	configPath     string
	logPath        string
	logMu          sync.Mutex
	consoleLogs    []ConsoleLog
	restartPending bool
	loginFailures  map[string]loginFailure
	captureWG      sync.WaitGroup
	sessionMu      sync.Mutex
	sessionLogPath string
	tpsMu          sync.RWMutex
	tpsServerID    string
	tpsValues      [3]float64
	tpsUpdatedAt   time.Time
	lastTPSRequest time.Time
	pingMu         sync.RWMutex
	pingServerID   string
	pingCache      slpPingResult
	pingUpdatedAt  time.Time
}

func New(path string) (*API, error) {
	a := &API{sessions: map[string]time.Time{}, csrfTokens: map[string]string{}, clients: map[*websocket.Conn]struct{}{}, configPath: path, logPath: path + ".console.log", loginFailures: map[string]loginFailure{}}
	b, e := os.ReadFile(path)
	if e == nil {
		if e = json.Unmarshal(b, &a.cfg); e != nil {
			return nil, e
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	if a.cfg.ServerDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("find user home directory: %w", err)
		}
		a.cfg.ServerDir = filepath.Join(home, "Desktop", "server")
	}
	if a.cfg.Java == "" {
		a.cfg.Java = "java"
	}
	if a.cfg.Jar == "" {
		a.cfg.Jar = "server.jar"
	}
	if len(a.cfg.JVMArgs) == 0 {
		a.cfg.JVMArgs = []string{"-Xms1G", "-Xmx2G", "-jar", a.cfg.Jar}
	}
	if err := a.ensureServerRegistry(); err != nil {
		return nil, err
	}
	a.loadConsoleHistory()
	a.importMinecraftConsoleHistory()
	go a.statsLoop()
	return a, nil
}
func write(w http.ResponseWriter, status int, v envelope) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func ok(w http.ResponseWriter, v any) { write(w, 200, envelope{Success: true, Data: v}) }
func fail(w http.ResponseWriter, status int, code, msg string) {
	write(w, status, envelope{Error: &apiError{code, msg}})
}
func (a *API) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("/api/v1/auth/login", a.login)
	m.HandleFunc("/api/v1/ws", a.websocket)
	m.HandleFunc("/api/v1/auth/logout", a.auth(a.logout))
	m.HandleFunc("/api/v1/auth/me", a.auth(a.me))
	m.HandleFunc("/api/v1/server/status", a.auth(a.status))
	m.HandleFunc("/api/v1/dashboard", a.auth(a.status))
	m.HandleFunc("/api/v1/server/start", a.auth(a.start))
	m.HandleFunc("/api/v1/server/stop", a.auth(a.stop))
	m.HandleFunc("/api/v1/server/restart", a.auth(a.restart))
	m.HandleFunc("/api/v1/server/kill", a.auth(a.kill))
	m.HandleFunc("/api/v1/server/command", a.auth(a.command))
	m.HandleFunc("/api/v1/server/logs", a.auth(a.serverLogs))
	m.HandleFunc("/api/v1/server/log-sessions", a.auth(a.sessionLogs))
	m.HandleFunc("/api/v1/server/log-sessions/download", a.auth(a.downloadSessionLog))
	m.HandleFunc("/api/v1/server/listing", a.auth(a.serverListing))
	m.HandleFunc("/api/v1/server/icon", a.auth(a.serverIcon))
	m.HandleFunc("/api/v1/players", a.auth(a.players))
	m.HandleFunc("/api/v1/servers", a.auth(a.servers))
	m.HandleFunc("/api/v1/servers/select", a.auth(a.selectServer))
	m.HandleFunc("/api/v1/servers/discover", a.auth(a.discoverServers))
	m.HandleFunc("/api/v1/servers/logo", a.auth(a.serverLogo))
	m.HandleFunc("/api/v1/config", a.auth(a.config))
	m.HandleFunc("/api/v1/files", a.auth(a.files))
	m.HandleFunc("/api/v1/files/read", a.auth(a.readFile))
	m.HandleFunc("/api/v1/files/write", a.auth(a.writeFile))
	m.HandleFunc("/api/v1/files/upload", a.auth(a.upload))
	m.HandleFunc("/api/v1/files/extract", a.auth(a.extractArchive))
	m.HandleFunc("/api/v1/files/download", a.auth(a.download))
	m.HandleFunc("/api/v1/files/mkdir", a.auth(a.mkdir))
	m.HandleFunc("/api/v1/files/rename", a.auth(a.rename))
	m.HandleFunc("/api/v1/backups", a.auth(a.backups))
	m.HandleFunc("/api/v1/backups/download", a.auth(a.backupDownload))
	m.Handle("/", webui.Handler())
	return cors(m)
}
func (a *API) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, e := r.Cookie("mc_panel_session")
		if e != nil {
			fail(w, 401, "UNAUTHENTICATED", "Login required")
			return
		}
		a.mu.Lock()
		until, ok := a.sessions[c.Value]
		csrf, csrfOK := a.csrfTokens[c.Value]
		a.mu.Unlock()
		if !ok || time.Now().After(until) {
			fail(w, 401, "UNAUTHENTICATED", "Session expired")
			return
		}
		if r.Method != "GET" && (!csrfOK || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(csrf)) != 1) {
			fail(w, 403, "CSRF_REQUIRED", "Valid CSRF token required")
			return
		}
		next(w, r)
	}
}
func (a *API) login(w http.ResponseWriter, r *http.Request) {
	ip, _, errIP := net.SplitHostPort(r.RemoteAddr)
	if errIP != nil {
		ip = r.RemoteAddr
	}
	now := time.Now()
	a.mu.Lock()
	lf := a.loginFailures[ip]
	if now.Sub(lf.since) > time.Minute {
		lf = loginFailure{since: now}
	}
	if lf.count >= 5 {
		a.mu.Unlock()
		fail(w, 429, "RATE_LIMITED", "Too many login attempts; wait one minute")
		return
	}
	a.mu.Unlock()
	var x struct {
		Password string `json:"password"`
	}
	_ = json.NewDecoder(r.Body).Decode(&x)
	if a.cfg.PasswordHash == "" || !auth.VerifyPassword(a.cfg.PasswordHash, x.Password) {
		a.mu.Lock()
		lf := a.loginFailures[ip]
		if now.Sub(lf.since) > time.Minute {
			lf = loginFailure{since: now}
		}
		lf.count++
		a.loginFailures[ip] = lf
		a.mu.Unlock()
		fail(w, 401, "INVALID_CREDENTIALS", "Invalid credentials")
		return
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	csrfBytes := make([]byte, 32)
	if _, err := rand.Read(csrfBytes); err != nil {
		fail(w, 500, "SESSION_FAILED", "Could not create session")
		return
	}
	csrf := hex.EncodeToString(csrfBytes)
	a.mu.Lock()
	delete(a.loginFailures, ip)
	a.sessions[id] = time.Now().Add(12 * time.Hour)
	a.csrfTokens[id] = csrf
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "mc_panel_session", Value: id, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: true, Path: "/", Expires: time.Now().Add(12 * time.Hour)})
	ok(w, map[string]any{"authenticated": true, "csrf_token": csrf})
}
func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	if c, e := r.Cookie("mc_panel_session"); e == nil {
		a.mu.Lock()
		delete(a.sessions, c.Value)
		delete(a.csrfTokens, c.Value)
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: "mc_panel_session", Value: "", MaxAge: -1, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	ok(w, map[string]bool{"logged_out": true})
}
func (a *API) me(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("mc_panel_session")
	if err != nil {
		fail(w, 401, "UNAUTHENTICATED", "Login required")
		return
	}
	a.mu.Lock()
	csrf := a.csrfTokens[cookie.Value]
	a.mu.Unlock()
	ok(w, map[string]any{"authenticated": true, "csrf_token": csrf})
}
func (a *API) status(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	running := a.cmd != nil && a.cmd.Process != nil
	serverID := a.cfg.ActiveServerID
	args := append([]string(nil), a.cfg.JVMArgs...)
	pid := 0
	uptime := int64(0)
	if running {
		pid = a.cmd.Process.Pid
		uptime = int64(time.Since(a.started).Seconds())
	}
	a.mu.Unlock()
	snap, err := stats.Collect(pid)
	data := map[string]any{"running": running, "pid": pid, "uptime_seconds": uptime}
	if err == nil {
		if heap := configuredHeap(args); heap > 0 && float64(heap) > float64(snap.SystemRAMBytes)*0.70 {
			data["memory_warning"] = fmt.Sprintf("Configured maximum Java heap is %s of %s system RAM. This leaves limited memory for CachyOS and other processes; change JVM arguments in Settings if intended.", formatBytes(heap), formatBytes(snap.SystemRAMBytes))
		}
		data["minecraft_cpu_percent"] = snap.MinecraftCPUPercent
		data["minecraft_ram_bytes"] = snap.MinecraftRAMBytes
		data["system_cpu_percent"] = snap.SystemCPUPercent
		data["system_ram_bytes"] = snap.SystemRAMBytes
		data["available_ram_bytes"] = snap.AvailableRAMBytes
		data["panel_ram_bytes"] = snap.PanelRAMBytes
		data["panel_cpu_percent"] = snap.PanelCPUPercent
	}
	a.tpsMu.RLock()
	if a.tpsServerID == serverID && !a.tpsUpdatedAt.IsZero() {
		data["tps_1m"] = a.tpsValues[0]
		data["tps_5m"] = a.tpsValues[1]
		data["tps_15m"] = a.tpsValues[2]
		data["tps_updated_at"] = a.tpsUpdatedAt.UTC().Format(time.RFC3339)
	}
	a.tpsMu.RUnlock()
	if running {
		a.pingMu.RLock()
		if a.pingServerID == serverID && !a.pingUpdatedAt.IsZero() && a.pingCache.Attempted {
			data["ping_ok"] = a.pingCache.OK
			data["ping_latency_ms"] = a.pingCache.LatencyMS
			if a.pingCache.OK {
				data["players_online"] = a.pingCache.PlayersOnline
				data["players_max"] = a.pingCache.PlayersMax
				data["players"] = fmt.Sprintf("%d / %d", a.pingCache.PlayersOnline, a.pingCache.PlayersMax)
			}
		}
		a.pingMu.RUnlock()
	}
	ok(w, data)
}
func (a *API) statsLoop() {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		a.mu.Lock()
		now := time.Now()
		for id, expiry := range a.sessions {
			if now.After(expiry) {
				delete(a.sessions, id)
				delete(a.csrfTokens, id)
			}
		}
		for ip, attempt := range a.loginFailures {
			if now.Sub(attempt.since) > 2*time.Minute {
				delete(a.loginFailures, ip)
			}
		}
		pid := 0
		serverID := a.cfg.ActiveServerID
		serverDir := a.cfg.ServerDir
		var tpsInput io.WriteCloser
		if a.cmd != nil && a.cmd.Process != nil {
			pid = a.cmd.Process.Pid
			if a.stdin != nil && now.Sub(a.lastTPSRequest) >= 30*time.Second {
				a.lastTPSRequest = now
				tpsInput = a.stdin
			}
		}
		a.mu.Unlock()
		if tpsInput != nil {
			_, _ = io.WriteString(tpsInput, "tps\n")
		}
		if pid > 0 {
			go a.refreshPingCache(serverID, serverDir)
		} else {
			a.clearPingCache()
		}
		snap, err := stats.Collect(pid)
		if err == nil {
			a.broadcast("stats.update", snap)
		}
	}
}
func (a *API) refreshPingCache(serverID, serverDir string) {
	props, _, err := readServerProperties(serverDir)
	if err != nil {
		return
	}
	port := 25565
	if v, ok := props["server-port"]; ok {
		if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && parsed >= 1 && parsed <= 65535 {
			port = parsed
		}
	}
	host := "127.0.0.1"
	if ip := strings.TrimSpace(props["server-ip"]); ip != "" && ip != "0.0.0.0" && ip != "::" && ip != "*" {
		host = ip
	}
	res := probeMinecraftSLP(host, port)
	a.pingMu.Lock()
	a.pingServerID = serverID
	a.pingCache = res
	a.pingUpdatedAt = time.Now()
	a.pingMu.Unlock()
}
func (a *API) clearPingCache() {
	a.pingMu.Lock()
	a.pingServerID = ""
	a.pingCache = slpPingResult{}
	a.pingUpdatedAt = time.Time{}
	a.pingMu.Unlock()
}
func (a *API) start(w http.ResponseWriter, r *http.Request) {
	pid, err := a.launch()
	if err != nil {
		a.recordConsoleLog("error", "start failed: "+err.Error())
		if strings.Contains(err.Error(), "already") {
			fail(w, 409, "ALREADY_RUNNING", err.Error())
		} else {
			fail(w, 500, "START_FAILED", err.Error())
		}
		return
	}
	a.recordConsoleLog("info", fmt.Sprintf("Server started with PID %d", pid))
	ok(w, map[string]any{"started": true, "pid": pid})
}
func (a *API) launch() (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cmd != nil && a.cmd.Process != nil {
		return 0, errors.New("already running")
	}
	jarPath := a.cfg.Jar
	if filepath.IsAbs(jarPath) || strings.Contains(jarPath, "..") {
		return 0, errors.New("jar must be a filename under server directory")
	}
	if existing := findExistingServer(a.cfg.ServerDir, jarPath); existing > 0 {
		return 0, fmt.Errorf("server JAR already appears to be running as PID %d", existing)
	}
	if _, err := os.Stat(filepath.Join(a.cfg.ServerDir, jarPath)); err != nil {
		return 0, err
	}
	args := append([]string(nil), a.cfg.JVMArgs...)
	c := exec.Command(a.cfg.Java, args...)
	c.Dir = a.cfg.ServerDir
	in, err := c.StdinPipe()
	if err != nil {
		return 0, err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return 0, err
	}
	errout, err := c.StderrPipe()
	if err != nil {
		return 0, err
	}
	if err = c.Start(); err != nil {
		return 0, err
	}
	a.cmd = c
	a.stdin = in
	a.started = time.Now()
	a.lastTPSRequest = a.started
	serverID := a.cfg.ActiveServerID
	serverName := "Minecraft Server"
	for _, profile := range a.cfg.Servers {
		if profile.ID == serverID {
			serverName = profile.Name
			break
		}
	}
	a.beginConsoleSession(serverID, serverName)
	a.captureWG.Add(2)
	go func() { defer a.captureWG.Done(); a.capture(out, "stdout") }()
	go func() { defer a.captureWG.Done(); a.capture(errout, "stderr") }()
	pid := c.Process.Pid
	a.broadcast("server.started", map[string]any{"pid": pid})
	go func() {
		waitErr := c.Wait()
		a.captureWG.Wait()
		a.mu.Lock()
		a.cmd = nil
		a.stdin = nil
		restart := a.restartPending
		a.restartPending = false
		a.mu.Unlock()
		if waitErr != nil {
			a.recordConsoleLog("error", fmt.Sprintf("Server process %d exited: %v", pid, waitErr))
			a.broadcast("server.crashed", map[string]any{"pid": pid, "error": waitErr.Error()})
		} else {
			a.recordConsoleLog("info", fmt.Sprintf("Server process %d stopped", pid))
			a.broadcast("server.stopped", map[string]any{"pid": pid})
		}
		a.endConsoleSession()
		if restart {
			if _, err := a.launch(); err != nil {
				a.recordConsoleLog("error", "restart failed: "+err.Error())
			}
		}
	}()
	return pid, nil
}
func (a *API) capture(r io.Reader, stream string) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		fmt.Printf("[minecraft] %s\n", line)
		level := classifyMinecraftLogLine(line)
		if stream == "stderr" {
			level = "error"
		}
		a.updateTPSFromLine(line)
		a.recordConsoleLog(level, line)
	}
	if err := scanner.Err(); err != nil {
		a.recordConsoleLog("error", "console stream read error: "+err.Error())
	}
}
func (a *API) command(w http.ResponseWriter, r *http.Request) {
	var x struct {
		Command string `json:"command"`
	}
	_ = json.NewDecoder(r.Body).Decode(&x)
	if strings.ContainsAny(x.Command, "\r\n") {
		fail(w, 400, "INVALID_COMMAND", "One command per request")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stdin == nil {
		fail(w, 409, "NOT_RUNNING", "Server is not running")
		return
	}
	_, e := io.WriteString(a.stdin, x.Command+"\n")
	if e != nil {
		fail(w, 500, "WRITE_FAILED", e.Error())
		return
	}
	ok(w, map[string]bool{"sent": true})
}
func (a *API) stop(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	p := a.stdin
	a.restartPending = false
	a.mu.Unlock()
	if p == nil {
		fail(w, 409, "NOT_RUNNING", "Server is not running")
		return
	}
	_, e := io.WriteString(p, "stop\n")
	if e != nil {
		fail(w, 500, "STOP_FAILED", e.Error())
		return
	}
	ok(w, map[string]bool{"stopping": true})
}
func (a *API) kill(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("confirm") != "true" {
		fail(w, 400, "CONFIRMATION_REQUIRED", "Set confirm=true to force stop")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.restartPending = false
	if a.cmd == nil || a.cmd.Process == nil {
		fail(w, 409, "NOT_RUNNING", "Server is not running")
		return
	}
	e := a.cmd.Process.Kill()
	if e != nil {
		fail(w, 500, "KILL_FAILED", e.Error())
		return
	}
	ok(w, map[string]bool{"killed": true})
}
func (a *API) restart(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	if a.cmd == nil || a.stdin == nil {
		a.mu.Unlock()
		fail(w, 409, "NOT_RUNNING", "Server is not running")
		return
	}
	a.restartPending = true
	_, err := io.WriteString(a.stdin, "stop\n")
	if err != nil {
		a.restartPending = false
		a.mu.Unlock()
		fail(w, 500, "RESTART_FAILED", err.Error())
		return
	}
	a.mu.Unlock()
	ok(w, map[string]bool{"restart_requested": true})
}
func (a *API) config(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		a.mu.Lock()
		c := a.cfg
		c.Servers = cloneServerProfiles(a.cfg.Servers)
		a.mu.Unlock()
		c.PasswordHash = ""
		ok(w, c)
		return
	}
	var c Config
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024))
	if err := dec.Decode(&c); err != nil {
		fail(w, 400, "BAD_JSON", "Invalid config JSON")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if c.ServerDir != a.cfg.ServerDir {
		fail(w, 400, "IMMUTABLE_PATH", "Select a server from the Servers page to change its directory")
		return
	}
	if strings.TrimSpace(c.Java) == "" || strings.TrimSpace(c.Jar) == "" || len(c.JVMArgs) > 64 || filepath.IsAbs(c.Jar) || filepath.Base(c.Jar) != c.Jar || strings.Contains(c.Jar, "..") {
		fail(w, 400, "INVALID_CONFIG", "Java, JAR, and at most 64 JVM arguments are required")
		return
	}
	if err := validateJVMArgs(c.JVMArgs, c.Jar); err != nil {
		fail(w, 400, "INVALID_JVM_ARGS", err.Error())
		return
	}
	c.PasswordHash = a.cfg.PasswordHash
	c.Bind = a.cfg.Bind
	c.Servers = cloneServerProfiles(a.cfg.Servers)
	c.ActiveServerID = a.cfg.ActiveServerID
	c.ServersRoot = a.cfg.ServersRoot
	c.Servers = updateActiveProfile(c.Servers, c.ActiveServerID, c)
	if err := a.persistConfig(c); err != nil {
		fail(w, 500, "CONFIG_SAVE_FAILED", err.Error())
		return
	}
	a.cfg = c
	c.PasswordHash = ""
	ok(w, c)
}
func (a *API) resolve(rel string) (string, error) {
	return resolveInDir(a.cfg.ServerDir, rel)
}
func (a *API) files(w http.ResponseWriter, r *http.Request) {
	p, e := a.resolve(r.URL.Query().Get("path"))
	if e != nil {
		fail(w, 400, "INVALID_PATH", e.Error())
		return
	}
	if r.Method == http.MethodDelete {
		base, _ := filepath.Abs(a.cfg.ServerDir)
		if p == base {
			fail(w, 400, "ROOT_DELETE_FORBIDDEN", "The server root cannot be deleted")
			return
		}
		if e := os.RemoveAll(p); e != nil {
			fail(w, 400, "DELETE_FAILED", e.Error())
			return
		}
		ok(w, map[string]bool{"deleted": true})
		return
	}
	if r.Method != http.MethodGet {
		fail(w, 405, "METHOD_NOT_ALLOWED", "Method not allowed")
		return
	}
	es, e := os.ReadDir(p)
	if e != nil {
		fail(w, 400, "READ_FAILED", e.Error())
		return
	}
	v := []map[string]any{}
	for _, x := range es {
		v = append(v, map[string]any{"name": x.Name(), "directory": x.IsDir()})
	}
	ok(w, v)
}
func (a *API) readFile(w http.ResponseWriter, r *http.Request) {
	p, e := a.resolve(r.URL.Query().Get("path"))
	if e != nil {
		fail(w, 400, "INVALID_PATH", e.Error())
		return
	}
	b, e := os.ReadFile(p)
	if e != nil {
		fail(w, 404, "READ_FAILED", e.Error())
		return
	}
	ok(w, map[string]string{"content": string(b)})
}
func (a *API) writeFile(w http.ResponseWriter, r *http.Request) {
	var x struct{ Path, Content string }
	_ = json.NewDecoder(r.Body).Decode(&x)
	p, e := a.resolve(x.Path)
	if e != nil {
		fail(w, 400, "INVALID_PATH", e.Error())
		return
	}
	if e = os.WriteFile(p, []byte(x.Content), 0600); e != nil {
		fail(w, 400, "WRITE_FAILED", e.Error())
		return
	}
	ok(w, map[string]bool{"saved": true})
}
func (a *API) upload(w http.ResponseWriter, r *http.Request) {
	if _, e := a.resolve(r.URL.Query().Get("path")); e != nil {
		fail(w, 400, "INVALID_PATH", e.Error())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 512<<20)
	f, h, e := r.FormFile("file")
	if e != nil {
		fail(w, 400, "UPLOAD_FAILED", e.Error())
		return
	}
	defer f.Close()
	relName := r.FormValue("relative_path")
	if relName == "" {
		relName = filepath.Base(h.Filename)
	}
	if strings.ContainsAny(relName, "\\\\\x00") || filepath.IsAbs(relName) {
		fail(w, 400, "INVALID_PATH", "Invalid upload file path")
		return
	}
	relName = filepath.Clean(filepath.FromSlash(relName))
	if relName == "." || relName == ".." || strings.HasPrefix(relName, ".."+string(os.PathSeparator)) {
		fail(w, 400, "INVALID_PATH", "Invalid upload file path")
		return
	}
	destRel := filepath.Join(r.URL.Query().Get("path"), relName)
	dest, err := a.resolve(destRel)
	if err != nil {
		fail(w, 400, "INVALID_PATH", err.Error())
		return
	}
	if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		fail(w, 400, "UPLOAD_FAILED", err.Error())
		return
	}
	o, e := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	created := e == nil
	if e == nil {
		_, e = io.Copy(o, f)
		closeErr := o.Close()
		if e == nil {
			e = closeErr
		}
	}
	if e != nil {
		if created {
			_ = os.Remove(dest)
		}
		fail(w, 400, "UPLOAD_FAILED", e.Error())
		return
	}
	ok(w, map[string]any{"uploaded": true, "path": filepath.ToSlash(destRel)})
}
func (a *API) download(w http.ResponseWriter, r *http.Request) {
	p, e := a.resolve(r.URL.Query().Get("path"))
	if e != nil {
		fail(w, 400, "INVALID_PATH", e.Error())
		return
	}
	http.ServeFile(w, r, p)
}
func (a *API) mkdir(w http.ResponseWriter, r *http.Request) {
	var x struct {
		Path string `json:"path"`
	}
	_ = json.NewDecoder(r.Body).Decode(&x)
	p, e := a.resolve(x.Path)
	if e == nil {
		e = os.Mkdir(p, 0700)
	}
	if e != nil {
		fail(w, 400, "MKDIR_FAILED", e.Error())
		return
	}
	ok(w, map[string]bool{"created": true})
}
func (a *API) rename(w http.ResponseWriter, r *http.Request) {
	var x struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	_ = json.NewDecoder(r.Body).Decode(&x)
	p, e := a.resolve(x.From)
	if e == nil {
		q, er := a.resolve(x.To)
		e = er
		if e == nil {
			e = os.Rename(p, q)
		}
	}
	if e != nil {
		fail(w, 400, "RENAME_FAILED", e.Error())
		return
	}
	ok(w, map[string]bool{"renamed": true})
}
func (a *API) backups(w http.ResponseWriter, r *http.Request) {
	dir := filepath.Join(a.cfg.ServerDir, "backups")
	switch r.Method {
	case http.MethodGet:
		es, e := os.ReadDir(dir)
		if errors.Is(e, os.ErrNotExist) {
			ok(w, []any{})
			return
		}
		if e != nil {
			fail(w, 500, "BACKUP_LIST_FAILED", e.Error())
			return
		}
		out := make([]map[string]any, 0, len(es))
		for _, entry := range es {
			if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			info, e := entry.Info()
			if e != nil {
				continue
			}
			out = append(out, map[string]any{"id": entry.Name(), "size_bytes": info.Size(), "modified_at": info.ModTime().UTC().Format(time.RFC3339)})
		}
		ok(w, out)
		return
	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		if id == "" || filepath.Base(id) != id || strings.ContainsAny(id, "/\\") {
			fail(w, 400, "BAD_ID", "Invalid backup id")
			return
		}
		p := filepath.Join(dir, id)
		fi, e := os.Lstat(p)
		if e != nil {
			fail(w, 404, "BACKUP_NOT_FOUND", "Backup not found")
			return
		}
		if fi.Mode()&os.ModeSymlink != 0 || fi.IsDir() {
			fail(w, 400, "INVALID_BACKUP", "Not a regular backup file")
			return
		}
		if e = os.Remove(p); e != nil {
			fail(w, 500, "BACKUP_DELETE_FAILED", e.Error())
			return
		}
		ok(w, map[string]bool{"deleted": true})
		return
	case http.MethodPost:
		if !a.backupMu.TryLock() {
			fail(w, 409, "BACKUP_IN_PROGRESS", "Another backup is in progress")
			return
		}
		defer a.backupMu.Unlock()
		if e := os.MkdirAll(dir, 0700); e != nil {
			fail(w, 500, "BACKUP_FAILED", e.Error())
			return
		}
		name := time.Now().UTC().Format("20060102-150405.000000") + ".zip"
		archive := filepath.Join(dir, name)
		f, e := os.OpenFile(archive, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			fail(w, 500, "BACKUP_FAILED", e.Error())
			return
		}
		zw := zip.NewWriter(f)
		base, e := filepath.Abs(a.cfg.ServerDir)
		if e != nil {
			f.Close()
			os.Remove(archive)
			fail(w, 500, "BACKUP_FAILED", e.Error())
			return
		}
		walkErr := filepath.Walk(base, func(p string, info os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			rel, e := filepath.Rel(base, p)
			if e != nil {
				return e
			}
			if rel == "." {
				return nil
			}
			if rel == "backups" || strings.HasPrefix(rel, "backups"+string(os.PathSeparator)) {
				if info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return nil
			}
			if info.IsDir() {
				return nil
			}
			h, e := zw.Create(filepath.ToSlash(rel))
			if e != nil {
				return e
			}
			src, e := os.Open(p)
			if e != nil {
				return e
			}
			_, copyErr := io.Copy(h, src)
			closeErr := src.Close()
			if copyErr != nil {
				return copyErr
			}
			return closeErr
		})
		closeZipErr := zw.Close()
		closeFileErr := f.Close()
		if walkErr != nil || closeZipErr != nil || closeFileErr != nil {
			os.Remove(archive)
			e = errors.Join(walkErr, closeZipErr, closeFileErr)
			fail(w, 500, "BACKUP_FAILED", e.Error())
			return
		}
		ok(w, map[string]string{"id": name})
		return
	default:
		fail(w, 405, "METHOD_NOT_ALLOWED", "Method not allowed")
	}
}
func (a *API) backupDownload(w http.ResponseWriter, r *http.Request) {
	id := filepath.Base(r.URL.Query().Get("id"))
	if id == "." || id == "" {
		fail(w, 400, "BAD_ID", "Missing id")
		return
	}
	http.ServeFile(w, r, filepath.Join(a.cfg.ServerDir, "backups", id))
}

func cors(next http.Handler) http.Handler {
	allowed := map[string]bool{"http://localhost:5173": true, "http://127.0.0.1:5173": true}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if allowed[origin] {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-CSRF-Token")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			if !allowed[origin] {
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func configuredHeap(args []string) uint64 {
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-Xmx") {
			continue
		}
		raw := strings.TrimSpace(strings.TrimPrefix(arg, "-Xmx"))
		if raw == "" {
			continue
		}
		unit := strings.ToUpper(raw[len(raw)-1:])
		mult := uint64(1)
		switch unit {
		case "K":
			mult = 1024
			raw = raw[:len(raw)-1]
		case "M":
			mult = 1024 * 1024
			raw = raw[:len(raw)-1]
		case "G":
			mult = 1024 * 1024 * 1024
			raw = raw[:len(raw)-1]
		}
		n, err := strconv.ParseUint(raw, 10, 64)
		if err == nil {
			return n * mult
		}
	}
	return 0
}
func formatBytes(n uint64) string {
	if n >= 1024*1024*1024 {
		return fmt.Sprintf("%.1f GiB", float64(n)/(1024*1024*1024))
	}
	return fmt.Sprintf("%.0f MiB", float64(n)/(1024*1024))
}

func findExistingServer(serverDir, jar string) int {
	if runtime.GOOS != "linux" {
		return 0
	}
	target, err := filepath.Abs(filepath.Join(serverDir, jar))
	if err != nil {
		return 0
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil {
			continue
		}
		args := bytes.Split(raw, []byte{0})
		for i := 0; i+1 < len(args); i++ {
			if string(args[i]) != "-jar" {
				continue
			}
			candidate := string(args[i+1])
			if !filepath.IsAbs(candidate) {
				candidate = filepath.Join(serverDir, candidate)
			}
			candidate, err = filepath.Abs(candidate)
			if err == nil && candidate == target {
				return pid
			}
		}
	}
	return 0
}

func validateJVMArgs(args []string, jar string) error {
	if len(args) == 0 {
		return errors.New("JVM arguments must include -jar and the configured JAR")
	}
	jarAt := -1
	minCount, maxCount := 0, 0
	for i, arg := range args {
		if strings.ContainsAny(arg, "\x00\r\n") {
			return errors.New("startup arguments cannot contain NUL or newline characters")
		}
		if arg == "-jar" {
			if jarAt >= 0 {
				return errors.New("startup arguments may contain only one -jar flag")
			}
			jarAt = i
		}
		if strings.HasPrefix(arg, "-Xms") {
			minCount++
		}
		if strings.HasPrefix(arg, "-Xmx") {
			maxCount++
		}
	}
	if jarAt < 0 || jarAt+1 >= len(args) || args[jarAt+1] != jar {
		return errors.New("-jar argument must be followed by the configured server JAR")
	}
	if minCount > 1 || maxCount > 1 {
		return errors.New("specify at most one -Xms and one -Xmx")
	}
	min, max := configuredMinimumHeap(args), configuredHeap(args)
	if min > 0 && max > 0 && min > max {
		return errors.New("minimum heap cannot exceed maximum heap")
	}
	return nil
}
func configuredMinimumHeap(args []string) uint64 {
	for _, arg := range args {
		if strings.HasPrefix(arg, "-Xms") {
			return parseHeap(strings.TrimPrefix(arg, "-Xms"))
		}
	}
	return 0
}
func parseHeap(raw string) uint64 {
	if raw == "" {
		return 0
	}
	mult := uint64(1)
	unit := strings.ToUpper(raw[len(raw)-1:])
	switch unit {
	case "K":
		mult = 1024
		raw = raw[:len(raw)-1]
	case "M":
		mult = 1024 * 1024
		raw = raw[:len(raw)-1]
	case "G":
		mult = 1024 * 1024 * 1024
		raw = raw[:len(raw)-1]
	}
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0
	}
	return n * mult
}
