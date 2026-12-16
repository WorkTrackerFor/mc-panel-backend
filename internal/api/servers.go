package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type ServerProfile struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	ServerDir   string   `json:"server_dir"`
	Java        string   `json:"java"`
	Jar         string   `json:"jar"`
	JVMArgs     []string `json:"jvm_args"`
	LogoDataURL string   `json:"logo_data_url,omitempty"`
}

type serverSummary struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Directory        string `json:"directory"`
	Active           bool   `json:"active"`
	Running          bool   `json:"running"`
	Ready            bool   `json:"ready"`
	LogoDataURL      string `json:"logo_data_url,omitempty"`
	HasMinecraftIcon bool   `json:"has_minecraft_icon"`
	Deletable        bool   `json:"deletable"`
}

func (a *API) ensureServerRegistry() error {
	changed := false
	if a.cfg.ServersRoot == "" {
		root, err := filepath.Abs(filepath.Join(filepath.Dir(a.cfg.ServerDir), "servers"))
		if err != nil {
			return err
		}
		a.cfg.ServersRoot = root
		changed = true
	}
	if len(a.cfg.Servers) == 0 {
		a.cfg.Servers = []ServerProfile{{
			ID:        "main",
			Name:      "Main Server",
			ServerDir: a.cfg.ServerDir,
			Java:      a.cfg.Java,
			Jar:       a.cfg.Jar,
			JVMArgs:   append([]string(nil), a.cfg.JVMArgs...),
		}}
		a.cfg.ActiveServerID = "main"
		changed = true
	}
	activeIndex := -1
	for i := range a.cfg.Servers {
		profile := &a.cfg.Servers[i]
		if profile.ID == "" {
			profile.ID = fmt.Sprintf("server-%d", i+1)
			changed = true
		}
		if profile.Name == "" {
			profile.Name = filepath.Base(profile.ServerDir)
			if profile.Name == "." || profile.Name == string(filepath.Separator) {
				profile.Name = "Minecraft Server"
			}
			changed = true
		}
		if profile.ServerDir == "" {
			profile.ServerDir = a.cfg.ServerDir
			changed = true
		}
		if profile.Java == "" {
			profile.Java = a.cfg.Java
			changed = true
		}
		if profile.Jar == "" {
			profile.Jar = a.cfg.Jar
			changed = true
		}
		if len(profile.JVMArgs) == 0 {
			profile.JVMArgs = append([]string(nil), a.cfg.JVMArgs...)
			changed = true
		}
		if profile.ID == a.cfg.ActiveServerID {
			activeIndex = i
		}
	}
	if activeIndex < 0 {
		activeIndex = 0
		a.cfg.ActiveServerID = a.cfg.Servers[0].ID
		changed = true
	}
	active := a.cfg.Servers[activeIndex]
	a.cfg.ServerDir = active.ServerDir
	a.cfg.Java = active.Java
	a.cfg.Jar = active.Jar
	a.cfg.JVMArgs = append([]string(nil), active.JVMArgs...)
	if changed {
		return a.persistConfig(a.cfg)
	}
	return nil
}

func cloneServerProfiles(profiles []ServerProfile) []ServerProfile {
	out := make([]ServerProfile, len(profiles))
	for i, profile := range profiles {
		out[i] = profile
		out[i].JVMArgs = append([]string(nil), profile.JVMArgs...)
	}
	return out
}

func updateActiveProfile(profiles []ServerProfile, activeID string, config Config) []ServerProfile {
	out := cloneServerProfiles(profiles)
	for i := range out {
		if out[i].ID == activeID {
			out[i].ServerDir = config.ServerDir
			out[i].Java = config.Java
			out[i].Jar = config.Jar
			out[i].JVMArgs = append([]string(nil), config.JVMArgs...)
			break
		}
	}
	return out
}

func (a *API) persistConfig(config Config) error {
	encoded, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(a.configPath), 0700); err != nil {
		return err
	}
	tmp := a.configPath + ".tmp"
	if err = os.WriteFile(tmp, append(encoded, '\n'), 0600); err != nil {
		return err
	}
	if err = os.Rename(tmp, a.configPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (a *API) servers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.mu.Lock()
		profiles := cloneServerProfiles(a.cfg.Servers)
		activeID := a.cfg.ActiveServerID
		serversRoot := a.cfg.ServersRoot
		running := a.cmd != nil && a.cmd.Process != nil
		a.mu.Unlock()
		out := make([]serverSummary, 0, len(profiles))
		for _, profile := range profiles {
			out = append(out, summarizeServer(profile, profile.ID == activeID, running && profile.ID == activeID, serversRoot))
		}
		ok(w, out)
	case http.MethodPost:
		a.createServer(w, r)
	case http.MethodDelete:
		a.deleteServer(w, r)
	default:
		fail(w, 405, "METHOD_NOT_ALLOWED", "Method not allowed")
	}
}

func (a *API) createServer(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&input); err != nil {
		fail(w, 400, "BAD_JSON", "A server name is required")
		return
	}
	name := strings.TrimSpace(input.Name)
	if name == "" || len([]rune(name)) > 64 {
		fail(w, 400, "INVALID_NAME", "Server name must be between 1 and 64 characters")
		return
	}
	slug := serverSlug(name)
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, profile := range a.cfg.Servers {
		if strings.EqualFold(profile.Name, name) {
			fail(w, 409, "SERVER_EXISTS", "A server with that name already exists")
			return
		}
	}
	if err := os.MkdirAll(a.cfg.ServersRoot, 0700); err != nil {
		fail(w, 500, "SERVER_CREATE_FAILED", err.Error())
		return
	}
	id := slug
	for suffix := 2; ; suffix++ {
		used := false
		for _, profile := range a.cfg.Servers {
			if profile.ID == id {
				used = true
				break
			}
		}
		dir := filepath.Join(a.cfg.ServersRoot, id)
		if !used {
			if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
				break
			} else if err != nil {
				fail(w, 500, "SERVER_CREATE_FAILED", err.Error())
				return
			}
		}
		id = fmt.Sprintf("%s-%d", slug, suffix)
	}
	serverDir := filepath.Join(a.cfg.ServersRoot, id)
	if err := os.Mkdir(serverDir, 0700); err != nil {
		fail(w, 500, "SERVER_CREATE_FAILED", err.Error())
		return
	}
	profile := ServerProfile{
		ID:        id,
		Name:      name,
		ServerDir: serverDir,
		Java:      a.cfg.Java,
		Jar:       "server.jar",
		JVMArgs:   serverArgsForJar(a.cfg.JVMArgs, "server.jar"),
	}
	next := a.cfg
	next.Servers = append(cloneServerProfiles(a.cfg.Servers), profile)
	if err := a.persistConfig(next); err != nil {
		_ = os.Remove(serverDir)
		fail(w, 500, "SERVER_CREATE_FAILED", err.Error())
		return
	}
	a.cfg = next
	ok(w, summarizeServer(profile, false, false, a.cfg.ServersRoot))
}

func (a *API) selectServer(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&input); err != nil || input.ID == "" {
		fail(w, 400, "BAD_JSON", "A server ID is required")
		return
	}
	a.mu.Lock()
	var selected *ServerProfile
	for i := range a.cfg.Servers {
		if a.cfg.Servers[i].ID == input.ID {
			selected = &a.cfg.Servers[i]
			break
		}
	}
	if selected == nil {
		a.mu.Unlock()
		fail(w, 404, "SERVER_NOT_FOUND", "Server not found")
		return
	}
	running := a.cmd != nil && a.cmd.Process != nil
	if running && selected.ID != a.cfg.ActiveServerID {
		a.mu.Unlock()
		fail(w, 409, "SERVER_RUNNING", "Stop the active server before switching servers")
		return
	}
	if running {
		profile := *selected
		serversRoot := a.cfg.ServersRoot
		profile.JVMArgs = append([]string(nil), selected.JVMArgs...)
		a.mu.Unlock()
		ok(w, summarizeServer(profile, true, true, serversRoot))
		return
	}
	next := a.cfg
	next.ActiveServerID = selected.ID
	next.ServerDir = selected.ServerDir
	next.Java = selected.Java
	next.Jar = selected.Jar
	next.JVMArgs = append([]string(nil), selected.JVMArgs...)
	if err := a.persistConfig(next); err != nil {
		a.mu.Unlock()
		fail(w, 500, "SERVER_SELECT_FAILED", err.Error())
		return
	}
	a.cfg = next
	profile := *selected
	serversRoot := a.cfg.ServersRoot
	profile.JVMArgs = append([]string(nil), selected.JVMArgs...)
	a.mu.Unlock()
	a.resetTPS(profile.ID)
	a.recordConsoleLog("info", "Selected server: "+profile.Name)
	a.broadcast("server.selected", map[string]string{"id": profile.ID, "name": profile.Name})
	ok(w, summarizeServer(profile, true, false, serversRoot))
}

func summarizeServer(profile ServerProfile, active, running bool, serversRoot string) serverSummary {
	ready := false
	if info, err := os.Stat(filepath.Join(profile.ServerDir, profile.Jar)); err == nil && info.Mode().IsRegular() {
		ready = true
	}
	_, iconValid, _, _, iconDataURL := readMinecraftIcon(profile.ServerDir)
	logo := profile.LogoDataURL
	if logo == "" && iconValid {
		logo = iconDataURL
	}
	return serverSummary{
		ID:               profile.ID,
		Name:             profile.Name,
		Directory:        filepath.Base(profile.ServerDir),
		Active:           active,
		Running:          running,
		Ready:            ready,
		LogoDataURL:      logo,
		HasMinecraftIcon: iconValid,
		Deletable:        isManagedServerDir(serversRoot, profile.ServerDir),
	}
}

func isManagedServerDir(serversRoot, serverDir string) bool {
	root, rootErr := filepath.Abs(serversRoot)
	dir, dirErr := filepath.Abs(serverDir)
	if rootErr != nil || dirErr != nil || filepath.Dir(dir) != root {
		return false
	}
	info, err := os.Lstat(dir)
	return os.IsNotExist(err) || err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
}

func serverSlug(name string) string {
	var out strings.Builder
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			out.WriteRune(r)
		} else if out.Len() > 0 && !strings.HasSuffix(out.String(), "-") {
			out.WriteByte('-')
		}
	}
	slug := strings.Trim(out.String(), "-")
	if slug == "" {
		return "server"
	}
	return slug
}

func serverArgsForJar(args []string, jar string) []string {
	out := make([]string, 0, len(args)+1)
	found := false
	for i := 0; i < len(args); i++ {
		if args[i] == "-jar" {
			out = append(out, "-jar", jar)
			found = true
			i++
			if i+1 < len(args) {
				out = append(out, args[i+1:]...)
			}
			break
		}
		out = append(out, args[i])
	}
	if !found {
		out = append(out, "-jar", jar)
	}
	return out
}
