package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type PlayerSummary struct {
	Name           string `json:"name"`
	UUID           string `json:"uuid,omitempty"`
	Kills          int64  `json:"kills"`
	PlayerKills    int64  `json:"player_kills"`
	MobKills       int64  `json:"mob_kills"`
	Deaths         int64  `json:"deaths"`
	PlaytimeSecond int64  `json:"playtime_seconds"`
	LastSeen       string `json:"last_seen,omitempty"`
	IsOp           bool   `json:"is_op"`
	IsBanned       bool   `json:"is_banned"`
}

type userCacheRecord struct {
	Name string `json:"name"`
	UUID string `json:"uuid"`
}

type playerStatsFile struct {
	Stats map[string]map[string]int64 `json:"stats"`
}

type playerAccessRecord struct {
	Name string `json:"name"`
	UUID string `json:"uuid"`
}

var minecraftUsernamePattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)

func (a *API) players(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		fail(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed")
		return
	}
	a.mu.Lock()
	serverDir := a.cfg.ServerDir
	serverID := a.cfg.ActiveServerID
	a.mu.Unlock()

	players := collectPlayerStats(serverDir)
	a.logMu.Lock()
	history := append([]ConsoleLog(nil), a.consoleLogs...)
	a.logMu.Unlock()
	mergePlayerJoinHistory(players, history, serverID)
	out := make([]PlayerSummary, 0, len(players))
	for _, player := range players {
		out = append(out, *player)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PlaytimeSecond != out[j].PlaytimeSecond {
			return out[i].PlaytimeSecond > out[j].PlaytimeSecond
		}
		if out[i].Kills != out[j].Kills {
			return out[i].Kills > out[j].Kills
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	ok(w, out)
}

func collectPlayerStats(serverDir string) map[string]*PlayerSummary {
	players := make(map[string]*PlayerSummary)
	byUUID := make(map[string]string)
	ensurePlayer := func(name, uuid string) *PlayerSummary {
		name = strings.TrimSpace(name)
		if name == "" {
			name = uuid
		}
		if name == "" {
			return nil
		}
		key := strings.ToLower(name)
		player := players[key]
		if player == nil {
			player = &PlayerSummary{Name: name}
			players[key] = player
		}
		if player.UUID == "" && uuid != "" {
			player.UUID = uuid
		}
		return player
	}

	if cache, err := os.ReadFile(filepath.Join(serverDir, "usercache.json")); err == nil {
		var records []userCacheRecord
		if json.Unmarshal(cache, &records) == nil {
			for _, record := range records {
				if !minecraftUsernamePattern.MatchString(record.Name) {
					continue
				}
				uuid := normalizePlayerUUID(record.UUID)
				if uuid != "" {
					byUUID[uuid] = record.Name
				}
				ensurePlayer(record.Name, uuid)
			}
		}
	}

	statsDir := filepath.Join(serverDir, "stats")
	if entries, err := os.ReadDir(statsDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".json") {
				continue
			}
			uuid := normalizePlayerUUID(strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())))
			if uuid == "" {
				continue
			}
			name := byUUID[uuid]
			player := ensurePlayer(name, uuid)
			if player == nil {
				continue
			}
			data, err := os.ReadFile(filepath.Join(statsDir, entry.Name()))
			if err != nil {
				continue
			}
			var document playerStatsFile
			if json.Unmarshal(data, &document) != nil {
				continue
			}
			player.PlayerKills = playerStat(document.Stats, "minecraft:player_kills", "player_kills")
			player.MobKills = playerStat(document.Stats, "minecraft:mob_kills", "mob_kills")
			player.Kills = player.PlayerKills + player.MobKills
			player.Deaths = playerStat(document.Stats, "minecraft:deaths", "deaths")
			ticks := playerStat(document.Stats, "minecraft:play_time", "play_time")
			if ticks == 0 {
				ticks = playerStat(document.Stats, "minecraft:play_one_minute", "play_one_minute")
			}
			player.PlaytimeSecond = ticks / 20
		}
	}

	for _, file := range listMinecraftLogFiles(serverDir) {
		_ = scanMinecraftLogFile(file, func(line string, timestamp time.Time) {
			if name, ok := playerNameFromLog(line); ok {
				player := ensurePlayer(name, "")
				setPlayerLastSeen(player, timestamp)
			}
		})
	}
	ops := readPlayerAccessList(filepath.Join(serverDir, "ops.json"))
	banned := readPlayerAccessList(filepath.Join(serverDir, "banned-players.json"))
	for _, player := range players {
		player.IsOp = playerInAccessList(player, ops)
		player.IsBanned = playerInAccessList(player, banned)
	}
	return players
}

func readPlayerAccessList(path string) map[string]struct{} {
	out := make(map[string]struct{})
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var records []playerAccessRecord
	if json.Unmarshal(data, &records) != nil {
		return out
	}
	for _, record := range records {
		if record.Name != "" {
			out["name:"+strings.ToLower(record.Name)] = struct{}{}
		}
		if uuid := normalizePlayerUUID(record.UUID); uuid != "" {
			out["uuid:"+uuid] = struct{}{}
		}
	}
	return out
}

func playerInAccessList(player *PlayerSummary, entries map[string]struct{}) bool {
	if _, ok := entries["name:"+strings.ToLower(player.Name)]; ok {
		return true
	}
	if uuid := normalizePlayerUUID(player.UUID); uuid != "" {
		_, ok := entries["uuid:"+uuid]
		return ok
	}
	return false
}

func playerStat(groups map[string]map[string]int64, keys ...string) int64 {
	for _, group := range groups {
		for _, key := range keys {
			if value, ok := group[key]; ok {
				return value
			}
		}
	}
	return 0
}

func normalizePlayerUUID(uuid string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(uuid), "-", ""))
}

func playerNameFromLog(line string) (string, bool) {
	message := serverLogMessage(line)
	for _, suffix := range []string{" joined the game", " left the game", " logged in with entity id"} {
		if strings.HasSuffix(message, suffix) {
			name := strings.TrimSpace(strings.TrimSuffix(message, suffix))
			return name, minecraftUsernamePattern.MatchString(name)
		}
	}
	if at := strings.Index(message, " lost connection:"); at > 0 {
		name := strings.TrimSpace(message[:at])
		return name, minecraftUsernamePattern.MatchString(name)
	}
	return "", false
}

func setPlayerLastSeen(player *PlayerSummary, timestamp time.Time) {
	if player == nil {
		return
	}
	value := timestamp.UTC().Format(time.RFC3339)
	if player.LastSeen == "" || value > player.LastSeen {
		player.LastSeen = value
	}
}

func mergePlayerJoinHistory(players map[string]*PlayerSummary, history []ConsoleLog, serverID string) {
	for _, entry := range history {
		if entry.ServerID != "" && entry.ServerID != serverID {
			continue
		}
		if name, ok := playerNameFromLog(entry.Message); ok {
			key := strings.ToLower(name)
			player := players[key]
			if player == nil {
				player = &PlayerSummary{Name: name}
				players[key] = player
			}
			if timestamp, err := time.Parse(time.RFC3339Nano, entry.Timestamp); err == nil {
				setPlayerLastSeen(player, timestamp)
			}
		}
	}
}
