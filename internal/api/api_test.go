package api

import (
	"archive/zip"
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"github.com/gorilla/websocket"
	"image"
	"image/color"
	"image/png"
	"mc-panel-backend/internal/auth"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestResolveRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	a := &API{cfg: Config{ServerDir: root}}
	if _, err := a.resolve("../outside"); err == nil {
		t.Fatal("expected traversal to be rejected")
	}
	got, err := a.resolve("world/level.dat")
	if err != nil {
		t.Fatalf("valid relative path rejected: %v", err)
	}
	if got != filepath.Join(root, "world", "level.dat") {
		t.Fatalf("unexpected resolved path %q", got)
	}
}

func TestResolveRejectsSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs elevated privileges on some Windows hosts")
	}
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	a := &API{cfg: Config{ServerDir: root}}
	if _, err := a.resolve(filepath.Join("link", "secret")); err == nil {
		t.Fatal("expected symlink escape to be rejected")
	}
}

func TestAuthRequiresValidCSRFForWrites(t *testing.T) {
	a := &API{sessions: map[string]time.Time{"session": time.Now().Add(time.Hour)}, csrfTokens: map[string]string{"session": "csrf"}}
	h := a.auth(func(w http.ResponseWriter, r *http.Request) { ok(w, map[string]bool{"ok": true}) })
	req := httptest.NewRequest("POST", "/test", nil)
	req.AddCookie(&http.Cookie{Name: "mc_panel_session", Value: "session"})
	rec := httptest.NewRecorder()
	h(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF: status %d", rec.Code)
	}
	req = httptest.NewRequest("POST", "/test", nil)
	req.AddCookie(&http.Cookie{Name: "mc_panel_session", Value: "session"})
	req.Header.Set("X-CSRF-Token", "csrf")
	rec = httptest.NewRecorder()
	h(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid CSRF rejected: status %d", rec.Code)
	}
}
func TestLoginIssuesSecureHttpOnlySession(t *testing.T) {
	hash, err := auth.HashPassword("a sufficiently long test password")
	if err != nil {
		t.Fatal(err)
	}
	a := &API{cfg: Config{PasswordHash: hash}, sessions: map[string]time.Time{}, csrfTokens: map[string]string{}}
	req := httptest.NewRequest("POST", "/login", strings.NewReader(`{"password":"a sufficiently long test password"}`))
	req.TLS = &tls.ConnectionState{}
	rec := httptest.NewRecorder()
	a.login(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login status %d: %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie flags incorrect: %#v", cookies)
	}
}
func TestWebSocketRejectsUnauthenticatedRequest(t *testing.T) {
	a := &API{sessions: map[string]time.Time{}, clients: map[*websocket.Conn]struct{}{}}
	r := httptest.NewRequest("GET", "/api/v1/ws", nil)
	w := httptest.NewRecorder()
	a.websocket(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}

func TestProcessLifecycleAndDuplicateStart(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses a Linux executable test fixture")
	}
	root := t.TempDir()
	jar := filepath.Join(root, "server.jar")
	if err := os.WriteFile(jar, []byte("jar"), 0600); err != nil {
		t.Fatal(err)
	}
	java := filepath.Join(root, "fake-java")
	script := "#!/bin/sh\necho ready\nwhile IFS= read -r line; do [ \\\"$line\\\" = stop ] && exit 0; done\n"
	if err := os.WriteFile(java, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	a := &API{cfg: Config{ServerDir: root, Java: java, Jar: "server.jar", JVMArgs: []string{"-jar", "server.jar"}}, sessions: map[string]time.Time{}, csrfTokens: map[string]string{}, clients: map[*websocket.Conn]struct{}{}}
	pid, err := a.launch()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.launch(); err == nil {
		t.Fatal("duplicate process start was accepted")
	}
	req := httptest.NewRequest("POST", "/stop", nil)
	rec := httptest.NewRecorder()
	a.stop(rec, req)
	if rec.Code != 200 {
		t.Fatalf("stop response %d: %s", rec.Code, rec.Body.String())
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		running := a.cmd != nil
		a.mu.Unlock()
		if !running {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("process %d did not stop", pid)
}

func TestBackupCreatesArchiveExcludingBackupFolder(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "server.properties"), []byte("motd=test"), 0600); err != nil {
		t.Fatal(err)
	}
	a := &API{cfg: Config{ServerDir: root}}
	req := httptest.NewRequest("POST", "/backups", nil)
	rec := httptest.NewRecorder()
	a.backups(rec, req)
	if rec.Code != 200 {
		t.Fatalf("backup status %d: %s", rec.Code, rec.Body.String())
	}
	var env struct {
		Success bool `json:"success"`
		Data    struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if !env.Success || env.Data.ID == "" {
		t.Fatalf("backup response invalid: %s", rec.Body.String())
	}
	z, err := zip.OpenReader(filepath.Join(root, "backups", env.Data.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	found := false
	for _, f := range z.File {
		if f.Name == "server.properties" {
			found = true
		}
	}
	if !found {
		t.Fatal("archive missing server.properties")
	}
	for _, f := range z.File {
		if strings.HasPrefix(f.Name, "backups/") {
			t.Fatal("archive recursively included backups")
		}
	}
}

func TestValidateJVMArgs(t *testing.T) {
	if err := validateJVMArgs([]string{"-Xms1024M", "-Xmx4096M", "-XX:+UseG1GC", "-jar", "server.jar", "--nogui"}, "server.jar"); err != nil {
		t.Fatalf("expected valid JVM arguments: %v", err)
	}
	if err := validateJVMArgs([]string{"-Xms4096M", "-Xmx1024M", "-jar", "server.jar"}, "server.jar"); err == nil {
		t.Fatal("expected minimum heap greater than max to fail")
	}
	if err := validateJVMArgs([]string{"-Xmx4096M", "-jar", "other.jar"}, "server.jar"); err == nil {
		t.Fatal("expected mismatched JAR to fail")
	}
}

func makeUploadRequest(t *testing.T, rootPath, filename, relative, content string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", filepath.Base(filename))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if relative != "" {
		if err := form.WriteField("relative_path", relative); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/upload?path="+rootPath, &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	return req
}

func TestUploadAcceptsFileAndPreservesFolderRelativePath(t *testing.T) {
	root := t.TempDir()
	a := &API{cfg: Config{ServerDir: root}}
	req := makeUploadRequest(t, "", "config.yml", "plugins/example/config.yml", "enabled: true")
	rec := httptest.NewRecorder()
	a.upload(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload status %d: %s", rec.Code, rec.Body.String())
	}
	got, err := os.ReadFile(filepath.Join(root, "plugins", "example", "config.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "enabled: true" {
		t.Fatalf("unexpected uploaded content %q", got)
	}
}

func TestUploadDoesNotOverwriteExistingFile(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "server.jar")
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	a := &API{cfg: Config{ServerDir: root}}
	req := makeUploadRequest(t, "", "server.jar", "", "replace")
	rec := httptest.NewRecorder()
	a.upload(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatal("upload unexpectedly replaced an existing file")
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "keep" {
		t.Fatalf("existing file was changed: %q", got)
	}
}

func TestExtractArchiveRejectsPathTraversal(t *testing.T) {
	root := t.TempDir()
	archivePath := filepath.Join(root, "bad.zip")
	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	entry, err := zw.Create("../outside.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = entry.Write([]byte("unsafe"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	a := &API{cfg: Config{ServerDir: root}}
	body, _ := json.Marshal(map[string]string{"path": "bad.zip", "destination": "out"})
	req := httptest.NewRequest(http.MethodPost, "/extract", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	a.extractArchive(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected traversal rejection, got %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "outside.txt")); !os.IsNotExist(err) {
		t.Fatal("traversal wrote outside the server root")
	}
}

func TestExtractArchiveWritesFilesAndNeverOverwrites(t *testing.T) {
	root := t.TempDir()
	archivePath := filepath.Join(root, "pack.zip")
	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	entry, err := zw.Create("folder/settings.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = entry.Write([]byte("new settings"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	a := &API{cfg: Config{ServerDir: root}}
	body, _ := json.Marshal(map[string]string{"path": "pack.zip", "destination": "unpacked"})
	req := httptest.NewRequest(http.MethodPost, "/extract", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	a.extractArchive(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("extract status %d: %s", rec.Code, rec.Body.String())
	}
	target := filepath.Join(root, "unpacked", "folder", "settings.txt")
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new settings" {
		t.Fatalf("unexpected extracted content %q", got)
	}
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	a.extractArchive(rec, httptest.NewRequest(http.MethodPost, "/extract", bytes.NewReader(body)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected conflict, got %d: %s", rec.Code, rec.Body.String())
	}
	got, err = os.ReadFile(target)
	if err != nil || string(got) != "keep" {
		t.Fatalf("existing extracted file was changed: %q, %v", got, err)
	}
}

func TestServerRegistryCreateAndSelect(t *testing.T) {
	root := t.TempDir()
	mainProfile := ServerProfile{ID: "main", Name: "Main Server", ServerDir: root, Java: "java", Jar: "server.jar", JVMArgs: []string{"-Xmx2G", "-jar", "server.jar"}}
	a := &API{cfg: Config{ServerDir: root, Java: "java", Jar: "server.jar", JVMArgs: mainProfile.JVMArgs, Servers: []ServerProfile{mainProfile}, ActiveServerID: "main", ServersRoot: filepath.Join(root, "servers")}, configPath: filepath.Join(root, "config.json")}
	body := bytes.NewBufferString(`{"name":"Creative World"}`)
	rec := httptest.NewRecorder()
	a.servers(rec, httptest.NewRequest(http.MethodPost, "/servers", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("create status %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Data serverSummary `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Data.ID == "" || created.Data.Active {
		t.Fatalf("bad created server response: %+v", created.Data)
	}
	if _, err := os.Stat(filepath.Join(root, "servers", created.Data.ID)); err != nil {
		t.Fatalf("server directory was not created: %v", err)
	}
	selectBody, _ := json.Marshal(map[string]string{"id": created.Data.ID})
	rec = httptest.NewRecorder()
	a.selectServer(rec, httptest.NewRequest(http.MethodPost, "/servers/select", bytes.NewReader(selectBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("select status %d: %s", rec.Code, rec.Body.String())
	}
	if a.cfg.ActiveServerID != created.Data.ID {
		t.Fatalf("active server id = %q", a.cfg.ActiveServerID)
	}
	if a.cfg.Jar != "server.jar" || a.cfg.ServerDir != filepath.Join(root, "servers", created.Data.ID) {
		t.Fatalf("selected server config is incorrect: %+v", a.cfg)
	}
	a.cmd = &exec.Cmd{Process: &os.Process{Pid: 1234}}
	rec = httptest.NewRecorder()
	a.selectServer(rec, httptest.NewRequest(http.MethodPost, "/servers/select", bytes.NewReader(selectBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("reopening active running server should succeed, got %d: %s", rec.Code, rec.Body.String())
	}
	otherServerBody := bytes.NewBufferString(`{"id":"main"}`)
	rec = httptest.NewRecorder()
	a.selectServer(rec, httptest.NewRequest(http.MethodPost, "/servers/select", otherServerBody))
	if rec.Code != http.StatusConflict {
		t.Fatalf("switching away from a running server should fail, got %d", rec.Code)
	}
}

func TestConsoleLogHistorySurvivesReload(t *testing.T) {
	root := t.TempDir()
	logPath := filepath.Join(root, "console.jsonl")
	a := &API{logPath: logPath, cfg: Config{ActiveServerID: "main", Servers: []ServerProfile{{ID: "main", Name: "Main Server"}}}}
	a.recordConsoleLog("error", "java.lang.IllegalStateException: test")
	loaded := &API{logPath: logPath}
	loaded.loadConsoleHistory()
	rec := httptest.NewRecorder()
	loaded.serverLogs(rec, httptest.NewRequest(http.MethodGet, "/logs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("logs status %d", rec.Code)
	}
	var response struct {
		Data []ConsoleLog `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Data) != 1 || response.Data[0].Message != "java.lang.IllegalStateException: test" || response.Data[0].Level != "error" {
		t.Fatalf("persisted log was not restored: %+v", response.Data)
	}
}

func TestServerLogsReturnsAnEmptyArrayWhenThereIsNoHistory(t *testing.T) {
	loaded := &API{}
	rec := httptest.NewRecorder()
	loaded.serverLogs(rec, httptest.NewRequest(http.MethodGet, "/logs", nil))
	var response struct {
		Data []ConsoleLog `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Data == nil {
		t.Fatalf("expected an empty JSON array, got %s", rec.Body.String())
	}
}

func TestConsoleLogHistoryHasNoFiveThousandEntryLimit(t *testing.T) {
	root := t.TempDir()
	logPath := filepath.Join(root, "console.jsonl")
	file, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	encoder := json.NewEncoder(file)
	for i := 0; i < 5005; i++ {
		if err := encoder.Encode(ConsoleLog{Timestamp: time.Date(2026, 1, 1, 0, 0, i%60, 0, time.UTC).Format(time.RFC3339Nano), Level: "info", Message: "line-" + strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	loaded := &API{logPath: logPath}
	loaded.loadConsoleHistory()
	if len(loaded.consoleLogs) != 5005 {
		t.Fatalf("loaded %d log entries; want all 5005", len(loaded.consoleLogs))
	}
	rec := httptest.NewRecorder()
	loaded.serverLogs(rec, httptest.NewRequest(http.MethodGet, "/logs", nil))
	var response struct {
		Data []ConsoleLog `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Data) != 5005 {
		t.Fatalf("logs endpoint returned %d entries; want 5005", len(response.Data))
	}
}

func TestImportMinecraftConsoleHistoryBackfillsOnlyMissingLines(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "logs"), 0700); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(root, "config.json.console.log")
	serverLog := `[10:11:12] [Server thread/INFO]: Server started
[10:11:13] [Server thread/ERROR]: java.lang.IllegalStateException: broken`
	if err := os.WriteFile(filepath.Join(root, "logs", "latest.log"), []byte(serverLog), 0600); err != nil {
		t.Fatal(err)
	}
	a := &API{logPath: logPath, cfg: Config{ServerDir: root, ActiveServerID: "main", Servers: []ServerProfile{{ID: "main", Name: "Main Server", ServerDir: root}}}}
	a.importMinecraftConsoleHistory()
	a.importMinecraftConsoleHistory()
	if len(a.consoleLogs) != 2 {
		t.Fatalf("expected 2 imported console lines after repeat import, got %d", len(a.consoleLogs))
	}
	if a.consoleLogs[1].Level != "error" || !strings.Contains(a.consoleLogs[1].Message, "IllegalStateException") {
		t.Fatalf("error log was not classified correctly: %+v", a.consoleLogs[1])
	}
	loaded := &API{logPath: logPath}
	loaded.loadConsoleHistory()
	if len(loaded.consoleLogs) != 2 {
		t.Fatalf("expected imported history to persist, got %d entries", len(loaded.consoleLogs))
	}
}

func TestPlayerStatsIncludeCachedAndPreviouslyJoinedPlayers(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "stats"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "logs"), 0700); err != nil {
		t.Fatal(err)
	}
	uuid := "00000000-0000-0000-0000-000000000001"
	if err := os.WriteFile(filepath.Join(root, "usercache.json"), []byte(`[{"name":"Alex","uuid":"`+uuid+`"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	accessJSON := `[{"uuid":"` + uuid + `","name":"Alex","level":4}]`
	if err := os.WriteFile(filepath.Join(root, "ops.json"), []byte(accessJSON), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "banned-players.json"), []byte(accessJSON), 0600); err != nil {
		t.Fatal(err)
	}
	statsJSON := `{"stats":{"minecraft:custom":{"minecraft:play_time":72000,"minecraft:mob_kills":8,"minecraft:player_kills":2,"minecraft:deaths":3}}}`
	if err := os.WriteFile(filepath.Join(root, "stats", "00000000000000000000000000000001.json"), []byte(statsJSON), 0600); err != nil {
		t.Fatal(err)
	}
	serverLog := `[10:00:00] [Server thread/INFO]: Alex joined the game
[11:00:00] [Server thread/INFO]: Alex left the game
[11:05:00] [Server thread/INFO]: NewPlayer joined the game`
	if err := os.WriteFile(filepath.Join(root, "logs", "latest.log"), []byte(serverLog), 0600); err != nil {
		t.Fatal(err)
	}

	players := collectPlayerStats(root)
	alex := players["alex"]
	if alex == nil || alex.Kills != 10 || alex.Deaths != 3 || alex.PlaytimeSecond != 3600 {
		t.Fatalf("unexpected Alex stats: %+v", alex)
	}
	if alex.LastSeen == "" {
		t.Fatal("expected Alex's last-seen time to be populated")
	}
	if !alex.IsOp || !alex.IsBanned {
		t.Fatalf("expected operator and ban flags to be read: %+v", alex)
	}
	if players["newplayer"] == nil {
		t.Fatal("expected a player found only in join logs to be included")
	}
}

func TestDiscoverServersAddsFoldersThatContainAJar(t *testing.T) {
	root := t.TempDir()
	serversRoot := filepath.Join(root, "servers")
	serverDir := filepath.Join(serversRoot, "paper-smp")
	if err := os.MkdirAll(serverDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(serverDir, "paper-1.21.jar"), []byte("jar"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(serversRoot, "empty-folder"), 0700); err != nil {
		t.Fatal(err)
	}
	main := ServerProfile{ID: "main", Name: "Main Server", ServerDir: filepath.Join(root, "main"), Java: "java", Jar: "server.jar", JVMArgs: []string{"-Xmx1G", "-jar", "server.jar"}}
	a := &API{cfg: Config{ServerDir: main.ServerDir, Java: "java", Jar: main.Jar, JVMArgs: main.JVMArgs, Servers: []ServerProfile{main}, ActiveServerID: main.ID, ServersRoot: serversRoot}, configPath: filepath.Join(root, "config.json")}
	rec := httptest.NewRecorder()
	a.discoverServers(rec, httptest.NewRequest(http.MethodPost, "/servers/discover", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("discovery status %d: %s", rec.Code, rec.Body.String())
	}
	var result struct {
		Data struct {
			Added int `json:"added"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Data.Added != 1 || len(a.cfg.Servers) != 2 || a.cfg.Servers[1].Jar != "paper-1.21.jar" {
		t.Fatalf("unexpected discovery result: %+v; profiles=%+v", result, a.cfg.Servers)
	}
	rec = httptest.NewRecorder()
	a.discoverServers(rec, httptest.NewRequest(http.MethodPost, "/servers/discover", nil))
	if rec.Code != http.StatusOK || len(a.cfg.Servers) != 2 {
		t.Fatalf("repeat discovery added a duplicate: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteServerRequiresExactNameAndDeletesManagedFolder(t *testing.T) {
	root := t.TempDir()
	serversRoot := filepath.Join(root, "servers")
	serverDir := filepath.Join(serversRoot, "old-world")
	if err := os.MkdirAll(serverDir, 0700); err != nil {
		t.Fatal(err)
	}
	worldFile := filepath.Join(serverDir, "world.dat")
	if err := os.WriteFile(worldFile, []byte("world"), 0600); err != nil {
		t.Fatal(err)
	}
	main := ServerProfile{ID: "main", Name: "Main Server", ServerDir: filepath.Join(root, "main"), Java: "java", Jar: "server.jar", JVMArgs: []string{"-jar", "server.jar"}}
	other := ServerProfile{ID: "old-world", Name: "Old World", ServerDir: serverDir, Java: "java", Jar: "server.jar", JVMArgs: []string{"-jar", "server.jar"}}
	a := &API{cfg: Config{ServerDir: main.ServerDir, Java: "java", Jar: main.Jar, JVMArgs: main.JVMArgs, Servers: []ServerProfile{main, other}, ActiveServerID: "main", ServersRoot: serversRoot}, configPath: filepath.Join(root, "config.json")}
	wrong, _ := json.Marshal(map[string]string{"id": "old-world", "confirm_name": "wrong"})
	rec := httptest.NewRecorder()
	a.deleteServer(rec, httptest.NewRequest(http.MethodDelete, "/servers", bytes.NewReader(wrong)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong confirmation should fail, got %d", rec.Code)
	}
	correct, _ := json.Marshal(map[string]string{"id": "old-world", "confirm_name": "Old World"})
	rec = httptest.NewRecorder()
	a.deleteServer(rec, httptest.NewRequest(http.MethodDelete, "/servers", bytes.NewReader(correct)))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(serverDir); !os.IsNotExist(err) {
		t.Fatalf("server data folder still exists: %v", err)
	}
	if len(a.cfg.Servers) != 1 || a.cfg.Servers[0].ID != "main" {
		t.Fatalf("server registry not updated: %+v", a.cfg.Servers)
	}
}

func TestServerLogoAcceptsSmallPNGAndPersists(t *testing.T) {
	root := t.TempDir()
	var imageBuffer bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.NRGBA{R: 90, G: 120, B: 220, A: 255})
	if err := png.Encode(&imageBuffer, img); err != nil {
		t.Fatal(err)
	}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(imageBuffer.Bytes())
	profile := ServerProfile{ID: "main", Name: "Main Server", ServerDir: root, Java: "java", Jar: "server.jar"}
	a := &API{cfg: Config{ServerDir: root, Servers: []ServerProfile{profile}, ActiveServerID: "main"}, configPath: filepath.Join(root, "config.json")}
	body, _ := json.Marshal(map[string]string{"id": "main", "data_url": dataURL})
	rec := httptest.NewRecorder()
	a.serverLogo(rec, httptest.NewRequest(http.MethodPost, "/servers/logo", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("logo status %d: %s", rec.Code, rec.Body.String())
	}
	if a.cfg.Servers[0].LogoDataURL != dataURL {
		t.Fatal("logo was not saved in the server profile")
	}
}

func TestSessionLogsAreRenamedWithStartAndStopTimes(t *testing.T) {
	root := t.TempDir()
	a := &API{configPath: filepath.Join(root, "config.json")}
	a.beginConsoleSession("main", "Main SMP")
	a.storeConsoleLog(ConsoleLog{Timestamp: time.Now().UTC().Format(time.RFC3339), Level: "info", Message: "server booted", ServerID: "main", ServerName: "Main SMP"}, false)
	a.endConsoleSession()
	entries, err := os.ReadDir(filepath.Join(root, "logs"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !strings.Contains(entries[0].Name(), "_to_") || strings.HasSuffix(entries[0].Name(), "to-running.log") {
		t.Fatalf("expected a finalized start-to-stop filename, got %+v", entries)
	}
	content, err := os.ReadFile(filepath.Join(root, "logs", entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "server booted") {
		t.Fatalf("session log missed console output: %s", content)
	}
}

func TestTPSParserReadsPaperConsoleResponse(t *testing.T) {
	a := &API{cfg: Config{ActiveServerID: "main"}}
	a.updateTPSFromLine("[12:00:00] [Server thread/INFO]: TPS from last 1m, 5m, 15m: 19.8, 19.5, 18.2")
	a.tpsMu.RLock()
	defer a.tpsMu.RUnlock()
	if a.tpsValues != [3]float64{19.8, 19.5, 18.2} || a.tpsServerID != "main" {
		t.Fatalf("TPS values not parsed: %v", a.tpsValues)
	}
}

func TestEnsureServerRegistryMigratesExistingConfigWithoutChangingHeap(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	originalArgs := []string{"-Xms6656M", "-Xmx6656M", "-jar", "server.jar"}
	a := &API{cfg: Config{ServerDir: filepath.Join(root, "server"), Java: "java", Jar: "server.jar", JVMArgs: originalArgs, PasswordHash: "preserve-me", Bind: "127.0.0.1:8787"}, configPath: configPath}
	if err := a.ensureServerRegistry(); err != nil {
		t.Fatal(err)
	}
	if a.cfg.ActiveServerID != "main" || len(a.cfg.Servers) != 1 {
		t.Fatalf("unexpected migrated registry: %+v", a.cfg)
	}
	if strings.Join(a.cfg.JVMArgs, " ") != strings.Join(originalArgs, " ") {
		t.Fatalf("heap arguments changed: %v", a.cfg.JVMArgs)
	}
	stored, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var persisted Config
	if err := json.Unmarshal(stored, &persisted); err != nil {
		t.Fatal(err)
	}
	if persisted.PasswordHash != "preserve-me" || persisted.Bind != "127.0.0.1:8787" {
		t.Fatalf("migration did not preserve config fields: %+v", persisted)
	}
}
