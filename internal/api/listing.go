package api

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

type listingDiagnostic struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Fixable  bool   `json:"fixable,omitempty"`
}

type slpPingResult struct {
	Attempted     bool   `json:"attempted"`
	OK            bool   `json:"ok"`
	LatencyMS     int64  `json:"latency_ms,omitempty"`
	Error         string `json:"error,omitempty"`
	Version       string `json:"version,omitempty"`
	PlayersOnline int    `json:"players_online"`
	PlayersMax    int    `json:"players_max"`
	MOTD          string `json:"motd,omitempty"`
	Favicon       string `json:"favicon,omitempty"`
}

type serverListingPayload struct {
	ServerID             string              `json:"server_id"`
	ServerName           string              `json:"server_name"`
	Running              bool                `json:"running"`
	PropertiesExists     bool                `json:"properties_exists"`
	MOTD                 string              `json:"motd"`
	EnableStatus         bool                `json:"enable_status"`
	EnableQuery          bool                `json:"enable_query"`
	HideOnlinePlayers    bool                `json:"hide_online_players"`
	ServerPort           int                 `json:"server_port"`
	ServerIP             string              `json:"server_ip"`
	MaxPlayers           int                 `json:"max_players"`
	MinecraftIconExists  bool                `json:"minecraft_icon_exists"`
	MinecraftIconValid   bool                `json:"minecraft_icon_valid"`
	MinecraftIconWidth   int                 `json:"minecraft_icon_width,omitempty"`
	MinecraftIconHeight  int                 `json:"minecraft_icon_height,omitempty"`
	MinecraftIconDataURL string              `json:"minecraft_icon_data_url,omitempty"`
	PanelLogoDataURL     string              `json:"panel_logo_data_url,omitempty"`
	Ping                 slpPingResult       `json:"ping"`
	Diagnostics          []listingDiagnostic `json:"diagnostics"`
}

func resolveInDir(baseDir, rel string) (string, error) {
	base, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	if filepath.IsAbs(rel) {
		return "", errors.New("absolute paths forbidden")
	}
	p, err := filepath.Abs(filepath.Join(base, filepath.Clean(rel)))
	if err != nil || (p != base && !strings.HasPrefix(p, base+string(os.PathSeparator))) {
		return "", errors.New("path escapes server directory")
	}
	cur := p
	for cur != base {
		fi, err := os.Lstat(cur)
		if err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("symlink access forbidden")
		}
		cur = filepath.Dir(cur)
	}
	return p, nil
}

func (a *API) serverListing(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		profile, active, running, err := a.findServerProfile(id)
		if err != nil {
			fail(w, http.StatusNotFound, "SERVER_NOT_FOUND", err.Error())
			return
		}
		includePing := r.URL.Query().Get("ping") != "0"
		payload, err := buildServerListing(profile, running, includePing && active)
		if err != nil {
			fail(w, http.StatusInternalServerError, "LISTING_READ_FAILED", err.Error())
			return
		}
		ok(w, payload)
	case http.MethodPut:
		var input struct {
			ID                string  `json:"id"`
			MOTD              *string `json:"motd"`
			ConvertAmpersand  bool    `json:"convert_ampersand"`
			EnableStatus      *bool   `json:"enable_status"`
			EnableQuery       *bool   `json:"enable_query"`
			HideOnlinePlayers *bool   `json:"hide_online_players"`
			MaxPlayers        *int    `json:"max_players"`
			ServerPort        *int    `json:"server_port"`
			ServerIP          *string `json:"server_ip"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&input); err != nil {
			fail(w, http.StatusBadRequest, "BAD_JSON", "Invalid listing settings JSON")
			return
		}
		profile, active, running, err := a.findServerProfile(strings.TrimSpace(input.ID))
		if err != nil {
			fail(w, http.StatusNotFound, "SERVER_NOT_FOUND", err.Error())
			return
		}
		updates := make(map[string]string)
		if input.MOTD != nil {
			motd := strings.ReplaceAll(*input.MOTD, "\r\n", "\n")
			motd = strings.ReplaceAll(motd, "\r", "\n")
			if len([]rune(motd)) > 512 {
				fail(w, http.StatusBadRequest, "INVALID_MOTD", "MOTD must be 512 characters or fewer")
				return
			}
			if input.ConvertAmpersand {
				motd = translateAmpersandColorCodes(motd)
			}
			updates["motd"] = encodePropertyValue(motd)
		}
		if input.EnableStatus != nil {
			updates["enable-status"] = strconv.FormatBool(*input.EnableStatus)
		}
		if input.EnableQuery != nil {
			updates["enable-query"] = strconv.FormatBool(*input.EnableQuery)
		}
		if input.HideOnlinePlayers != nil {
			updates["hide-online-players"] = strconv.FormatBool(*input.HideOnlinePlayers)
		}
		if input.MaxPlayers != nil {
			if *input.MaxPlayers < 1 || *input.MaxPlayers > 100000 {
				fail(w, http.StatusBadRequest, "INVALID_MAX_PLAYERS", "Max players must be between 1 and 100,000")
				return
			}
			updates["max-players"] = strconv.Itoa(*input.MaxPlayers)
		}
		if input.ServerPort != nil {
			if *input.ServerPort < 1 || *input.ServerPort > 65535 {
				fail(w, http.StatusBadRequest, "INVALID_PORT", "Server port must be between 1 and 65535")
				return
			}
			updates["server-port"] = strconv.Itoa(*input.ServerPort)
		}
		if input.ServerIP != nil {
			ip := strings.TrimSpace(*input.ServerIP)
			if strings.ContainsAny(ip, "\r\n") {
				fail(w, http.StatusBadRequest, "INVALID_SERVER_IP", "Server IP cannot contain newlines")
				return
			}
			updates["server-ip"] = encodePropertyValue(ip)
		}
		if len(updates) == 0 {
			fail(w, http.StatusBadRequest, "NO_UPDATES", "No listing changes provided")
			return
		}
		if err := updateServerProperties(profile.ServerDir, updates); err != nil {
			fail(w, http.StatusInternalServerError, "PROPERTIES_SAVE_FAILED", err.Error())
			return
		}
		payload, err := buildServerListing(profile, running, active && running)
		if err != nil {
			fail(w, http.StatusInternalServerError, "LISTING_READ_FAILED", err.Error())
			return
		}
		ok(w, payload)
	default:
		fail(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed")
	}
}

func (a *API) serverIcon(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var input struct {
			ID            string `json:"id"`
			DataURL       string `json:"data_url"`
			SyncPanelLogo *bool  `json:"sync_panel_logo"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024*1024)).Decode(&input); err != nil || input.DataURL == "" {
			fail(w, http.StatusBadRequest, "BAD_JSON", "An image data URL is required")
			return
		}
		imageBytes, _, err := decodeImageDataURL(input.DataURL, 2*1024*1024)
		if err != nil {
			fail(w, http.StatusBadRequest, "INVALID_ICON", err.Error())
			return
		}
		png64, err := resizeTo64x64PNG(imageBytes)
		if err != nil {
			fail(w, http.StatusBadRequest, "INVALID_ICON", err.Error())
			return
		}
		profile, active, running, err := a.findServerProfile(strings.TrimSpace(input.ID))
		if err != nil {
			fail(w, http.StatusNotFound, "SERVER_NOT_FOUND", err.Error())
			return
		}
		if err := writeMinecraftIcon(profile.ServerDir, png64); err != nil {
			fail(w, http.StatusInternalServerError, "ICON_SAVE_FAILED", err.Error())
			return
		}
		syncPanel := input.SyncPanelLogo == nil || *input.SyncPanelLogo
		if syncPanel {
			panelDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png64)
			if len(imageBytes) <= 200*1024 {
				// Keep crisp higher-res panel logo if it already fits panel storage budget
				if cfg, _, err := image.DecodeConfig(bytes.NewReader(imageBytes)); err == nil && cfg.Width <= 1024 && cfg.Height <= 1024 {
					if strings.HasPrefix(input.DataURL, "data:image/png;base64,") || strings.HasPrefix(input.DataURL, "data:image/jpeg;base64,") {
						panelDataURL = input.DataURL
					}
				}
			}
			_ = a.updateProfileLogo(profile.ID, panelDataURL)
			profile.LogoDataURL = panelDataURL
		}
		payload, err := buildServerListing(profile, running, active && running)
		if err != nil {
			fail(w, http.StatusInternalServerError, "LISTING_READ_FAILED", err.Error())
			return
		}
		ok(w, payload)
	case http.MethodDelete:
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		profile, active, running, err := a.findServerProfile(id)
		if err != nil {
			fail(w, http.StatusNotFound, "SERVER_NOT_FOUND", err.Error())
			return
		}
		iconPath, err := resolveInDir(profile.ServerDir, "server-icon.png")
		if err != nil {
			fail(w, http.StatusBadRequest, "INVALID_PATH", err.Error())
			return
		}
		if err := os.Remove(iconPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			fail(w, http.StatusInternalServerError, "ICON_DELETE_FAILED", err.Error())
			return
		}
		if r.URL.Query().Get("clear_panel_logo") == "1" {
			_ = a.updateProfileLogo(profile.ID, "")
			profile.LogoDataURL = ""
		}
		payload, err := buildServerListing(profile, running, active && running)
		if err != nil {
			fail(w, http.StatusInternalServerError, "LISTING_READ_FAILED", err.Error())
			return
		}
		ok(w, payload)
	default:
		fail(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed")
	}
}

func (a *API) findServerProfile(id string) (ServerProfile, bool, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if id == "" {
		id = a.cfg.ActiveServerID
	}
	for _, profile := range a.cfg.Servers {
		if profile.ID == id {
			active := profile.ID == a.cfg.ActiveServerID
			running := active && a.cmd != nil && a.cmd.Process != nil
			profile.JVMArgs = append([]string(nil), profile.JVMArgs...)
			return profile, active, running, nil
		}
	}
	return ServerProfile{}, false, false, errors.New("server not found")
}

func (a *API) updateProfileLogo(id, dataURL string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	index := -1
	for i := range a.cfg.Servers {
		if a.cfg.Servers[i].ID == id {
			index = i
			break
		}
	}
	if index < 0 {
		return errors.New("server not found")
	}
	next := a.cfg
	next.Servers = cloneServerProfiles(a.cfg.Servers)
	next.Servers[index].LogoDataURL = dataURL
	if err := a.persistConfig(next); err != nil {
		return err
	}
	a.cfg = next
	return nil
}

func buildServerListing(profile ServerProfile, running, allowPing bool) (serverListingPayload, error) {
	props, exists, err := readServerProperties(profile.ServerDir)
	if err != nil {
		return serverListingPayload{}, err
	}
	motd := "A Minecraft Server"
	if v, ok := props["motd"]; ok {
		motd = v
	}
	enableStatus := true
	if v, ok := props["enable-status"]; ok {
		enableStatus = !strings.EqualFold(strings.TrimSpace(v), "false")
	}
	enableQuery := strings.EqualFold(strings.TrimSpace(props["enable-query"]), "true")
	hidePlayers := strings.EqualFold(strings.TrimSpace(props["hide-online-players"]), "true")
	port := 25565
	if v, ok := props["server-port"]; ok {
		if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && parsed >= 1 && parsed <= 65535 {
			port = parsed
		}
	}
	maxPlayers := 20
	if v, ok := props["max-players"]; ok {
		if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && parsed >= 0 {
			maxPlayers = parsed
		}
	}
	serverIP := strings.TrimSpace(props["server-ip"])

	iconExists, iconValid, iconW, iconH, iconDataURL := readMinecraftIcon(profile.ServerDir)

	var ping slpPingResult
	if running && allowPing {
		pingHost := "127.0.0.1"
		if serverIP != "" && serverIP != "0.0.0.0" && serverIP != "::" && serverIP != "*" {
			pingHost = serverIP
		}
		ping = probeMinecraftSLP(pingHost, port)
	}

	diags := make([]listingDiagnostic, 0, 4)
	if !enableStatus {
		diags = append(diags, listingDiagnostic{
			Code:     "STATUS_DISABLED",
			Severity: "error",
			Message:  "enable-status is set to false in server.properties. Minecraft's server list shows \"Can't connect to server\" even though clicking Join still connects.",
			Fixable:  true,
		})
	}
	if serverIP == "127.0.0.1" || strings.EqualFold(serverIP, "localhost") || serverIP == "::1" {
		diags = append(diags, listingDiagnostic{
			Code:     "LOCALHOST_BIND",
			Severity: "warning",
			Message:  fmt.Sprintf("server-ip is set to %q. Remote or Tailscale players cannot ping or join unless server-ip is blank or bound to your Tailscale/LAN IP.", serverIP),
		})
	}
	if iconExists && !iconValid {
		diags = append(diags, listingDiagnostic{
			Code:     "INVALID_ICON",
			Severity: "warning",
			Message:  fmt.Sprintf("server-icon.png is %d×%d, not a valid 64×64 PNG. Minecraft ignores or fails to render non-64×64 icons.", iconW, iconH),
		})
	}
	if hidePlayers {
		diags = append(diags, listingDiagnostic{
			Code:     "PLAYERS_HIDDEN",
			Severity: "info",
			Message:  "hide-online-players is enabled in server.properties; online player names are hidden on hover.",
		})
	}
	if running && allowPing && ping.Attempted && !ping.OK {
		diags = append(diags, listingDiagnostic{
			Code:     "PING_FAILED",
			Severity: "warning",
			Message:  fmt.Sprintf("Localhost Minecraft ping on port %d did not complete (%s). If the server just started, wait a few seconds; if enable-status was just changed, restart the server.", port, ping.Error),
		})
	}

	return serverListingPayload{
		ServerID:             profile.ID,
		ServerName:           profile.Name,
		Running:              running,
		PropertiesExists:     exists,
		MOTD:                 motd,
		EnableStatus:         enableStatus,
		EnableQuery:          enableQuery,
		HideOnlinePlayers:    hidePlayers,
		ServerPort:           port,
		ServerIP:             serverIP,
		MaxPlayers:           maxPlayers,
		MinecraftIconExists:  iconExists,
		MinecraftIconValid:   iconValid,
		MinecraftIconWidth:   iconW,
		MinecraftIconHeight:  iconH,
		MinecraftIconDataURL: iconDataURL,
		PanelLogoDataURL:     profile.LogoDataURL,
		Ping:                 ping,
		Diagnostics:          diags,
	}, nil
}

func readMinecraftIcon(serverDir string) (exists bool, valid bool, width int, height int, dataURL string) {
	iconPath, err := resolveInDir(serverDir, "server-icon.png")
	if err != nil {
		return false, false, 0, 0, ""
	}
	raw, err := os.ReadFile(iconPath)
	if err != nil {
		return false, false, 0, 0, ""
	}
	exists = true
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return true, false, 0, 0, ""
	}
	width, height = cfg.Width, cfg.Height
	if format == "png" && width == 64 && height == 64 && len(raw) <= 512*1024 {
		valid = true
		dataURL = "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
	}
	return exists, valid, width, height, dataURL
}

func writeMinecraftIcon(serverDir string, pngBytes []byte) error {
	if err := os.MkdirAll(serverDir, 0700); err != nil {
		return err
	}
	iconPath, err := resolveInDir(serverDir, "server-icon.png")
	if err != nil {
		return err
	}
	tmp := iconPath + ".tmp"
	if err := os.WriteFile(tmp, pngBytes, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, iconPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func decodeImageDataURL(dataURL string, maxDecodedBytes int) ([]byte, string, error) {
	var mimeType, encoded string
	for _, prefix := range []string{"data:image/png;base64,", "data:image/jpeg;base64,", "data:image/gif;base64,"} {
		if strings.HasPrefix(dataURL, prefix) {
			mimeType = strings.TrimSuffix(strings.TrimPrefix(prefix, "data:"), ";base64,")
			encoded = strings.TrimPrefix(dataURL, prefix)
			break
		}
	}
	if mimeType == "" {
		return nil, "", errors.New("choose a PNG, JPEG, or GIF image")
	}
	if len(encoded) > (maxDecodedBytes*4)/3+16 {
		return nil, "", errors.New("image file is too large")
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 || len(raw) > maxDecodedBytes {
		return nil, "", errors.New("could not decode the selected image")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 {
		return nil, "", errors.New("image must be valid and no larger than 4096 × 4096 pixels")
	}
	return raw, mimeType, nil
}

func resizeTo64x64PNG(imageBytes []byte) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(imageBytes))
	if err != nil {
		return nil, errors.New("unsupported or corrupted image file")
	}
	bounds := src.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()
	if srcW < 1 || srcH < 1 {
		return nil, errors.New("image has zero dimensions")
	}
	side := srcW
	if srcH < side {
		side = srcH
	}
	cropX := bounds.Min.X + (srcW-side)/2
	cropY := bounds.Min.Y + (srcH-side)/2

	dst := image.NewRGBA(image.Rect(0, 0, 64, 64))
	if side == 64 {
		for y := 0; y < 64; y++ {
			for x := 0; x < 64; x++ {
				dst.Set(x, y, src.At(cropX+x, cropY+y))
			}
		}
	} else if side < 64 && 64%side == 0 {
		// Preserve crisp pixel art for 16x16 / 32x32 icons
		scale := 64 / side
		for y := 0; y < 64; y++ {
			for x := 0; x < 64; x++ {
				dst.Set(x, y, src.At(cropX+x/scale, cropY+y/scale))
			}
		}
	} else {
		// Box-area / bilinear sampling for smooth crisp downscale or upscale
		for y := 0; y < 64; y++ {
			y0 := float64(y) * float64(side) / 64.0
			y1 := float64(y+1) * float64(side) / 64.0
			if side < 64 {
				// Bilinear sample for upscaling non-power-of-two small images
				sy := (float64(y)+0.5)*float64(side)/64.0 - 0.5
				for x := 0; x < 64; x++ {
					sx := (float64(x)+0.5)*float64(side)/64.0 - 0.5
					dst.SetRGBA(x, y, sampleBilinear(src, cropX, cropY, side, sx, sy))
				}
				continue
			}
			iy0 := int(y0)
			iy1 := int(y1)
			if iy1 <= iy0 {
				iy1 = iy0 + 1
			}
			if iy1 > side {
				iy1 = side
			}
			for x := 0; x < 64; x++ {
				x0 := float64(x) * float64(side) / 64.0
				x1 := float64(x+1) * float64(side) / 64.0
				ix0 := int(x0)
				ix1 := int(x1)
				if ix1 <= ix0 {
					ix1 = ix0 + 1
				}
				if ix1 > side {
					ix1 = side
				}
				var sr, sg, sb, sa uint64
				var count uint64
				for py := iy0; py < iy1; py++ {
					for px := ix0; px < ix1; px++ {
						r, g, b, a := src.At(cropX+px, cropY+py).RGBA()
						sr += uint64(r)
						sg += uint64(g)
						sb += uint64(b)
						sa += uint64(a)
						count++
					}
				}
				if count > 0 {
					dst.SetRGBA(x, y, color.RGBA{
						R: uint8((sr / count) >> 8),
						G: uint8((sg / count) >> 8),
						B: uint8((sb / count) >> 8),
						A: uint8((sa / count) >> 8),
					})
				}
			}
		}
	}

	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func sampleBilinear(src image.Image, ox, oy, side int, sx, sy float64) color.RGBA {
	clamp := func(v int) int {
		if v < 0 {
			return 0
		}
		if v >= side {
			return side - 1
		}
		return v
	}
	x0 := int(sx)
	if sx < 0 {
		x0 = 0
	}
	y0 := int(sy)
	if sy < 0 {
		y0 = 0
	}
	fx := sx - float64(x0)
	if fx < 0 {
		fx = 0
	}
	fy := sy - float64(y0)
	if fy < 0 {
		fy = 0
	}
	c00 := color.RGBAModel.Convert(src.At(ox+clamp(x0), oy+clamp(y0))).(color.RGBA)
	c10 := color.RGBAModel.Convert(src.At(ox+clamp(x0+1), oy+clamp(y0))).(color.RGBA)
	c01 := color.RGBAModel.Convert(src.At(ox+clamp(x0), oy+clamp(y0+1))).(color.RGBA)
	c11 := color.RGBAModel.Convert(src.At(ox+clamp(x0+1), oy+clamp(y0+1))).(color.RGBA)
	lerp := func(a, b, c, d uint8) uint8 {
		top := float64(a)*(1-fx) + float64(b)*fx
		bot := float64(c)*(1-fx) + float64(d)*fx
		val := top*(1-fy) + bot*fy + 0.5
		if val < 0 {
			return 0
		}
		if val > 255 {
			return 255
		}
		return uint8(val)
	}
	return color.RGBA{
		R: lerp(c00.R, c10.R, c01.R, c11.R),
		G: lerp(c00.G, c10.G, c01.G, c11.G),
		B: lerp(c00.B, c10.B, c01.B, c11.B),
		A: lerp(c00.A, c10.A, c01.A, c11.A),
	}
}

func readServerProperties(serverDir string) (map[string]string, bool, error) {
	props := make(map[string]string)
	p, err := resolveInDir(serverDir, "server.properties")
	if err != nil {
		return props, false, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return props, false, nil
		}
		return props, false, err
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 4096), 256*1024)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		trimmed := strings.TrimLeft(line, " \t")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "!") {
			continue
		}
		sep := indexUnescapedSeparator(trimmed)
		if sep < 0 {
			continue
		}
		key := unescapePropertyValue(strings.TrimSpace(trimmed[:sep]))
		val := unescapePropertyValue(strings.TrimLeft(trimmed[sep+1:], " \t"))
		props[key] = val
	}
	return props, true, scanner.Err()
}

func updateServerProperties(serverDir string, updates map[string]string) error {
	if err := os.MkdirAll(serverDir, 0700); err != nil {
		return err
	}
	p, err := resolveInDir(serverDir, "server.properties")
	if err != nil {
		return err
	}
	var lines []string
	data, err := os.ReadFile(p)
	if err == nil {
		normalized := strings.ReplaceAll(string(data), "\r\n", "\n")
		lines = strings.Split(normalized, "\n")
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	} else {
		lines = []string{"#Minecraft server properties"}
	}

	seen := make(map[string]bool, len(updates))
	out := make([]string, 0, len(lines)+len(updates))
	for _, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "!") {
			out = append(out, line)
			continue
		}
		sep := indexUnescapedSeparator(trimmed)
		if sep < 0 {
			out = append(out, line)
			continue
		}
		key := unescapePropertyValue(strings.TrimSpace(trimmed[:sep]))
		if newVal, ok := updates[key]; ok {
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, key+"="+newVal)
			continue
		}
		out = append(out, line)
	}
	// Deterministic order for newly added keys
	orderedKeys := []string{"motd", "enable-status", "enable-query", "hide-online-players", "max-players", "server-port", "server-ip"}
	for _, key := range orderedKeys {
		if newVal, ok := updates[key]; ok && !seen[key] {
			seen[key] = true
			out = append(out, key+"="+newVal)
		}
	}
	for key, newVal := range updates {
		if !seen[key] {
			out = append(out, key+"="+newVal)
		}
	}
	content := strings.Join(out, "\n") + "\n"
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func indexUnescapedSeparator(line string) int {
	escaped := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == '=' || ch == ':' {
			return i
		}
	}
	return -1
}

func unescapePropertyValue(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'f':
			b.WriteByte('\f')
		case '\\', ':', '=', ' ', '!':
			b.WriteByte(s[i])
		case 'u':
			if i+4 < len(s) {
				if v, err := strconv.ParseUint(s[i+1:i+5], 16, 16); err == nil {
					b.WriteRune(rune(v))
					i += 4
					continue
				}
			}
			b.WriteByte('u')
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func encodePropertyValue(s string) string {
	var b strings.Builder
	leading := true
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
			leading = false
		case '\n':
			b.WriteString(`\n`)
			leading = false
		case '\r':
			b.WriteString(`\r`)
			leading = false
		case '\t':
			b.WriteString(`\t`)
			leading = false
		case ' ':
			if leading {
				b.WriteString(`\ `)
			} else {
				b.WriteByte(' ')
			}
		default:
			leading = false
			if r >= 0x20 && r <= 0x7e {
				b.WriteRune(r)
			} else if r <= 0xffff {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				r1, r2 := utf16.EncodeRune(r)
				fmt.Fprintf(&b, `\u%04x\u%04x`, r1, r2)
			}
		}
	}
	return b.String()
}

func translateAmpersandColorCodes(s string) string {
	runes := []rune(s)
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(runes); i++ {
		if runes[i] == '&' && i+1 < len(runes) && isMinecraftColorCode(runes[i+1]) {
			b.WriteRune('§')
			b.WriteRune(toLowerASCII(runes[i+1]))
			i++
			continue
		}
		b.WriteRune(runes[i])
	}
	return b.String()
}

func isMinecraftColorCode(r rune) bool {
	return (r >= '0' && r <= '9') ||
		(r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') ||
		(r >= 'k' && r <= 'o') || (r >= 'K' && r <= 'O') ||
		r == 'r' || r == 'R'
}

func toLowerASCII(r rune) rune {
	if r >= 'A' && r <= 'Z' {
		return r + ('a' - 'A')
	}
	return r
}

func probeMinecraftSLP(host string, port int) slpPingResult {
	res := slpPingResult{Attempted: true}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp", addr, 800*time.Millisecond)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(1500 * time.Millisecond))

	// Build handshake packet (ID 0x00, protocol 765, addr, port, next state 1)
	var hs bytes.Buffer
	writeVarInt(&hs, 0x00)
	writeVarInt(&hs, 765)
	writeMCString(&hs, host)
	_ = binary.Write(&hs, binary.BigEndian, uint16(port))
	writeVarInt(&hs, 1)

	var frame bytes.Buffer
	writeVarInt(&frame, hs.Len())
	frame.Write(hs.Bytes())
	// Append Status Request packet (len 1, ID 0x00)
	frame.Write([]byte{0x01, 0x00})

	started := time.Now()
	if _, err := conn.Write(frame.Bytes()); err != nil {
		res.Error = err.Error()
		return res
	}

	br := bufio.NewReader(conn)
	pktLen, err := readVarInt(br)
	if err != nil {
		if errors.Is(err, io.EOF) {
			res.Error = "server closed status connection without replying (check enable-status=true)"
		} else {
			res.Error = err.Error()
		}
		return res
	}
	if pktLen <= 0 || pktLen > 1024*1024 {
		res.Error = "invalid status packet size"
		return res
	}
	pktBuf := make([]byte, pktLen)
	if _, err := io.ReadFull(br, pktBuf); err != nil {
		res.Error = err.Error()
		return res
	}
	pr := bytes.NewReader(pktBuf)
	pktID, err := readVarInt(pr)
	if err != nil || pktID != 0x00 {
		res.Error = "unexpected status packet ID"
		return res
	}
	jsonLen, err := readVarInt(pr)
	if err != nil || jsonLen < 0 || jsonLen > pr.Len() {
		res.Error = "invalid status JSON payload"
		return res
	}
	jsonBytes := make([]byte, jsonLen)
	if _, err := io.ReadFull(pr, jsonBytes); err != nil {
		res.Error = err.Error()
		return res
	}
	latency := time.Since(started).Milliseconds()

	// Optional Ping/Pong for true RTT
	var pingPkt [10]byte
	pingPkt[0] = 0x09
	pingPkt[1] = 0x01
	binary.BigEndian.PutUint64(pingPkt[2:], uint64(time.Now().UnixMilli()))
	pingStart := time.Now()
	if _, err := conn.Write(pingPkt[:]); err == nil {
		if pongLen, err := readVarInt(br); err == nil && pongLen == 9 {
			var pong [9]byte
			if _, err := io.ReadFull(br, pong[:]); err == nil && pong[0] == 0x01 {
				latency = time.Since(pingStart).Milliseconds()
			}
		}
	}

	var parsed struct {
		Version struct {
			Name string `json:"name"`
		} `json:"version"`
		Players struct {
			Max    int `json:"max"`
			Online int `json:"online"`
		} `json:"players"`
		Description json.RawMessage `json:"description"`
		Favicon     string          `json:"favicon"`
	}
	if err := json.Unmarshal(jsonBytes, &parsed); err != nil {
		res.Error = "could not parse status JSON: " + err.Error()
		return res
	}

	res.OK = true
	res.LatencyMS = latency
	res.Version = parsed.Version.Name
	res.PlayersOnline = parsed.Players.Online
	res.PlayersMax = parsed.Players.Max
	res.MOTD = flattenChatComponent(parsed.Description)
	res.Favicon = parsed.Favicon
	return res
}

func flattenChatComponent(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return str
	}
	var obj struct {
		Text  string            `json:"text"`
		Extra []json.RawMessage `json:"extra"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		var b strings.Builder
		b.WriteString(obj.Text)
		for _, child := range obj.Extra {
			b.WriteString(flattenChatComponent(child))
		}
		return b.String()
	}
	return ""
}

func writeVarInt(w *bytes.Buffer, value int) {
	u := uint32(value)
	for {
		if (u & ^uint32(0x7f)) == 0 {
			w.WriteByte(byte(u))
			return
		}
		w.WriteByte(byte((u & 0x7f) | 0x80))
		u >>= 7
	}
}

func writeMCString(w *bytes.Buffer, s string) {
	writeVarInt(w, len(s))
	w.WriteString(s)
}

func readVarInt(r io.ByteReader) (int, error) {
	var numRead int
	var result uint32
	for {
		b, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		value := uint32(b & 0x7f)
		result |= value << (7 * numRead)
		numRead++
		if numRead > 5 {
			return 0, errors.New("varint too big")
		}
		if (b & 0x80) == 0 {
			break
		}
	}
	return int(int32(result)), nil
}
