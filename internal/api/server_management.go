package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func (a *API) discoverServers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		fail(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed")
		return
	}
	a.mu.Lock()
	root := a.cfg.ServersRoot
	java := a.cfg.Java
	baseArgs := append([]string(nil), a.cfg.JVMArgs...)
	a.mu.Unlock()
	if root == "" {
		fail(w, http.StatusConflict, "SERVERS_ROOT_MISSING", "The server storage folder is not configured")
		return
	}
	root, err := filepath.Abs(root)
	if err != nil {
		fail(w, http.StatusInternalServerError, "DISCOVERY_FAILED", err.Error())
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			ok(w, map[string]any{"added": 0, "servers": []serverSummary{}})
			return
		}
		fail(w, http.StatusInternalServerError, "DISCOVERY_FAILED", err.Error())
		return
	}

	candidates := make([]ServerProfile, 0)
	for _, entry := range entries {
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		jar := findServerJar(dir)
		if jar == "" {
			continue
		}
		candidates = append(candidates, ServerProfile{
			Name: entry.Name(), ServerDir: dir, Java: java, Jar: jar,
			JVMArgs: serverArgsForJar(baseArgs, jar),
		})
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	knownDirs := make(map[string]bool, len(a.cfg.Servers))
	usedIDs := make(map[string]bool, len(a.cfg.Servers))
	usedNames := make(map[string]bool, len(a.cfg.Servers))
	for _, profile := range a.cfg.Servers {
		knownDirs[filepath.Clean(profile.ServerDir)] = true
		usedIDs[profile.ID] = true
		usedNames[strings.ToLower(profile.Name)] = true
	}
	next := a.cfg
	next.Servers = cloneServerProfiles(a.cfg.Servers)
	added := make([]serverSummary, 0)
	for _, candidate := range candidates {
		if knownDirs[filepath.Clean(candidate.ServerDir)] || usedNames[strings.ToLower(candidate.Name)] {
			continue
		}
		baseID := serverSlug(candidate.Name)
		id := baseID
		for suffix := 2; usedIDs[id]; suffix++ {
			id = fmt.Sprintf("%s-%d", baseID, suffix)
		}
		candidate.ID = id
		usedIDs[id] = true
		usedNames[strings.ToLower(candidate.Name)] = true
		knownDirs[filepath.Clean(candidate.ServerDir)] = true
		next.Servers = append(next.Servers, candidate)
		added = append(added, summarizeServer(candidate, false, false, root))
	}
	if len(added) > 0 {
		if err := a.persistConfig(next); err != nil {
			fail(w, http.StatusInternalServerError, "DISCOVERY_FAILED", err.Error())
			return
		}
		a.cfg = next
	}
	ok(w, map[string]any{"added": len(added), "servers": added})
}

func findServerJar(serverDir string) string {
	entries, err := os.ReadDir(serverDir)
	if err != nil {
		return ""
	}
	jars := make([]string, 0)
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !strings.EqualFold(filepath.Ext(entry.Name()), ".jar") {
			continue
		}
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			jars = append(jars, entry.Name())
		}
	}
	if len(jars) == 0 {
		return ""
	}
	sort.Strings(jars)
	for _, preferred := range []string{"server.jar", "paper.jar", "spigot.jar"} {
		for _, jar := range jars {
			if strings.EqualFold(jar, preferred) {
				return jar
			}
		}
	}
	return jars[0]
}

func (a *API) serverLogo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		fail(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed")
		return
	}
	var input struct {
		ID                string `json:"id"`
		DataURL           string `json:"data_url"`
		SyncMinecraftIcon *bool  `json:"sync_minecraft_icon"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 300*1024)).Decode(&input); err != nil || input.ID == "" {
		fail(w, http.StatusBadRequest, "BAD_JSON", "A server ID and PNG/JPEG logo are required")
		return
	}
	contentType := ""
	encoded := ""
	switch {
	case strings.HasPrefix(input.DataURL, "data:image/png;base64,"):
		contentType, encoded = "image/png", strings.TrimPrefix(input.DataURL, "data:image/png;base64,")
	case strings.HasPrefix(input.DataURL, "data:image/jpeg;base64,"):
		contentType, encoded = "image/jpeg", strings.TrimPrefix(input.DataURL, "data:image/jpeg;base64,")
	default:
		fail(w, http.StatusBadRequest, "INVALID_LOGO", "Choose a PNG or JPEG image")
		return
	}
	if len(encoded) > 280*1024 {
		fail(w, http.StatusRequestEntityTooLarge, "LOGO_TOO_LARGE", "Logo images must be 200 KB or smaller")
		return
	}
	imageBytes, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(imageBytes) > 200*1024 {
		fail(w, http.StatusBadRequest, "INVALID_LOGO", "Could not read the selected image")
		return
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(imageBytes))
	if err != nil || format != strings.TrimPrefix(contentType, "image/") || config.Width < 1 || config.Height < 1 || config.Width > 1024 || config.Height > 1024 {
		fail(w, http.StatusBadRequest, "INVALID_LOGO", "Logo must be a valid image no larger than 1024 × 1024 pixels")
		return
	}
	var png64 []byte
	syncMC := input.SyncMinecraftIcon == nil || *input.SyncMinecraftIcon
	if syncMC {
		png64, err = resizeTo64x64PNG(imageBytes)
		if err != nil {
			fail(w, http.StatusBadRequest, "INVALID_LOGO", "Could not resize logo for Minecraft server-icon.png")
			return
		}
	}
	a.mu.Lock()
	index := -1
	for i := range a.cfg.Servers {
		if a.cfg.Servers[i].ID == input.ID {
			index = i
			break
		}
	}
	if index < 0 {
		a.mu.Unlock()
		fail(w, http.StatusNotFound, "SERVER_NOT_FOUND", "Server not found")
		return
	}
	next := a.cfg
	next.Servers = cloneServerProfiles(a.cfg.Servers)
	next.Servers[index].LogoDataURL = input.DataURL
	if err := a.persistConfig(next); err != nil {
		a.mu.Unlock()
		fail(w, http.StatusInternalServerError, "LOGO_SAVE_FAILED", err.Error())
		return
	}
	a.cfg = next
	profile := next.Servers[index]
	active := profile.ID == next.ActiveServerID
	running := a.cmd != nil && a.cmd.Process != nil && active
	serversRoot := a.cfg.ServersRoot
	a.mu.Unlock()
	if syncMC && len(png64) > 0 {
		if err := writeMinecraftIcon(profile.ServerDir, png64); err != nil {
			fail(w, http.StatusInternalServerError, "ICON_SAVE_FAILED", err.Error())
			return
		}
	}
	ok(w, summarizeServer(profile, active, running, serversRoot))
}

func (a *API) deleteServer(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID          string `json:"id"`
		ConfirmName string `json:"confirm_name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&input); err != nil || input.ID == "" || input.ConfirmName == "" {
		fail(w, http.StatusBadRequest, "CONFIRMATION_REQUIRED", "Server ID and exact server name confirmation are required")
		return
	}

	a.mu.Lock()
	index := -1
	for i := range a.cfg.Servers {
		if a.cfg.Servers[i].ID == input.ID {
			index = i
			break
		}
	}
	if index < 0 {
		a.mu.Unlock()
		fail(w, http.StatusNotFound, "SERVER_NOT_FOUND", "Server not found")
		return
	}
	profile := a.cfg.Servers[index]
	if profile.ID == a.cfg.ActiveServerID {
		a.mu.Unlock()
		fail(w, http.StatusConflict, "ACTIVE_SERVER", "Switch to another server before deleting this one")
		return
	}
	if len(a.cfg.Servers) <= 1 {
		a.mu.Unlock()
		fail(w, http.StatusConflict, "LAST_SERVER", "The last server profile cannot be deleted")
		return
	}
	if input.ConfirmName != profile.Name {
		a.mu.Unlock()
		fail(w, http.StatusBadRequest, "CONFIRMATION_MISMATCH", "The confirmation name did not match")
		return
	}
	root, rootErr := filepath.Abs(a.cfg.ServersRoot)
	serverDir, dirErr := filepath.Abs(profile.ServerDir)
	if rootErr != nil || dirErr != nil || filepath.Dir(serverDir) != root {
		a.mu.Unlock()
		fail(w, http.StatusForbidden, "UNSAFE_DELETE", "Only a direct server folder inside the configured servers storage can be deleted")
		return
	}
	info, statErr := os.Lstat(serverDir)
	if statErr == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
		a.mu.Unlock()
		fail(w, http.StatusForbidden, "UNSAFE_DELETE", "Server folder is not a normal directory")
		return
	}
	if statErr != nil && !os.IsNotExist(statErr) {
		a.mu.Unlock()
		fail(w, http.StatusInternalServerError, "DELETE_FAILED", statErr.Error())
		return
	}

	next := a.cfg
	next.Servers = make([]ServerProfile, 0, len(a.cfg.Servers)-1)
	for _, server := range a.cfg.Servers {
		if server.ID != profile.ID {
			next.Servers = append(next.Servers, server)
		}
	}
	tombstone := filepath.Join(root, ".mc-panel-delete-"+serverSlug(profile.ID)+"-"+fmt.Sprint(time.Now().UnixNano()))
	moved := false
	if statErr == nil {
		if err := os.Rename(serverDir, tombstone); err != nil {
			a.mu.Unlock()
			fail(w, http.StatusInternalServerError, "DELETE_FAILED", err.Error())
			return
		}
		moved = true
	}
	if err := a.persistConfig(next); err != nil {
		if moved {
			_ = os.Rename(tombstone, serverDir)
		}
		a.mu.Unlock()
		fail(w, http.StatusInternalServerError, "DELETE_FAILED", err.Error())
		return
	}
	a.cfg = next
	a.mu.Unlock()

	cleanupPending := false
	if moved {
		if err := os.RemoveAll(tombstone); err != nil {
			cleanupPending = true
			a.recordConsoleLog("error", "deleted server profile but could not clean its folder: "+err.Error())
		}
	}
	a.recordConsoleLog("info", "Deleted server profile: "+profile.Name)
	ok(w, map[string]any{"deleted": true, "cleanup_pending": cleanupPending})
}
