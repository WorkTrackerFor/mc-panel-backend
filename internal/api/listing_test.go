package api

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServerListingReadsAndUpdatesPropertiesPreservingComments(t *testing.T) {
	root := t.TempDir()
	initial := "#Minecraft server properties\n#Thu Dec 16 10:00:00 UTC 2026\ndifficulty=hard\nenable-status=false\nmotd=Old Server\nserver-port=25565\n"
	if err := os.WriteFile(filepath.Join(root, "server.properties"), []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	profile := ServerProfile{ID: "main", Name: "Main SMP", ServerDir: root, Java: "java", Jar: "server.jar"}
	a := &API{cfg: Config{ServerDir: root, Servers: []ServerProfile{profile}, ActiveServerID: "main"}}

	rec := httptest.NewRecorder()
	a.serverListing(rec, httptest.NewRequest(http.MethodGet, "/api/v1/server/listing", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET listing status %d: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Data serverListingPayload `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Data.EnableStatus {
		t.Fatal("expected enable_status=false to be reported")
	}
	if len(got.Data.Diagnostics) == 0 || got.Data.Diagnostics[0].Code != "STATUS_DISABLED" {
		t.Fatalf("expected STATUS_DISABLED diagnostic, got %+v", got.Data.Diagnostics)
	}

	body := `{"motd":"&aEmerald &lCraft\n&7Survival","convert_ampersand":true,"enable_status":true,"max_players":40}`
	rec = httptest.NewRecorder()
	a.serverListing(rec, httptest.NewRequest(http.MethodPut, "/api/v1/server/listing", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT listing status %d: %s", rec.Code, rec.Body.String())
	}
	raw, err := os.ReadFile(filepath.Join(root, "server.properties"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "#Minecraft server properties") || !strings.Contains(text, "difficulty=hard") {
		t.Fatalf("existing comments/properties were lost:\n%s", text)
	}
	if !strings.Contains(text, "enable-status=true") || !strings.Contains(text, "max-players=40") {
		t.Fatalf("updated properties missing:\n%s", text)
	}
	if !strings.Contains(text, `motd=\u00a7aEmerald \u00a7lCraft\n\u00a77Survival`) {
		t.Fatalf("unexpected encoded motd in server.properties:\n%s", text)
	}

	props, _, err := readServerProperties(root)
	if err != nil {
		t.Fatal(err)
	}
	if props["motd"] != "§aEmerald §lCraft\n§7Survival" {
		t.Fatalf("round-tripped motd mismatch: %q", props["motd"])
	}
}

func TestServerIconResizesTo64x64PNGAndDeletesCleanly(t *testing.T) {
	root := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 120, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 120; x++ {
			img.Set(x, y, color.NRGBA{R: 34, G: 229, B: 138, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())

	profile := ServerProfile{ID: "main", Name: "Main SMP", ServerDir: root, Java: "java", Jar: "server.jar"}
	a := &API{cfg: Config{ServerDir: root, Servers: []ServerProfile{profile}, ActiveServerID: "main"}, configPath: filepath.Join(root, "config.json")}

	payload, _ := json.Marshal(map[string]any{"id": "main", "data_url": dataURL, "sync_panel_logo": true})
	rec := httptest.NewRecorder()
	a.serverIcon(rec, httptest.NewRequest(http.MethodPost, "/api/v1/server/icon", bytes.NewReader(payload)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST icon status %d: %s", rec.Code, rec.Body.String())
	}

	iconBytes, err := os.ReadFile(filepath.Join(root, "server-icon.png"))
	if err != nil {
		t.Fatalf("server-icon.png was not written: %v", err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(iconBytes))
	if err != nil || format != "png" || cfg.Width != 64 || cfg.Height != 64 {
		t.Fatalf("expected 64x64 PNG, got %dx%d format=%q err=%v", cfg.Width, cfg.Height, format, err)
	}

	rec = httptest.NewRecorder()
	a.serverIcon(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/server/icon?id=main", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE icon status %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, "server-icon.png")); !os.IsNotExist(err) {
		t.Fatalf("expected server-icon.png to be removed, err=%v", err)
	}
}

func TestProbeMinecraftSLPReadsStatusAndLatency(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		// Read handshake
		hsLen, err := readVarInt(br)
		if err != nil {
			return
		}
		_, _ = io.CopyN(io.Discard, br, int64(hsLen))
		// Read status request
		reqLen, err := readVarInt(br)
		if err != nil {
			return
		}
		_, _ = io.CopyN(io.Discard, br, int64(reqLen))

		// Send status response
		statusJSON := `{"version":{"name":"Paper 1.21.4","protocol":769},"players":{"max":20,"online":3},"description":{"text":"Emerald Craft"}}`
		var pkt bytes.Buffer
		writeVarInt(&pkt, 0x00)
		writeMCString(&pkt, statusJSON)
		var frame bytes.Buffer
		writeVarInt(&frame, pkt.Len())
		frame.Write(pkt.Bytes())
		_, _ = conn.Write(frame.Bytes())

		// Echo ping packet
		pingLen, err := readVarInt(br)
		if err == nil && pingLen == 9 {
			var pingBuf [9]byte
			if _, err := io.ReadFull(br, pingBuf[:]); err == nil {
				var pong bytes.Buffer
				writeVarInt(&pong, 9)
				pong.Write(pingBuf[:])
				_, _ = conn.Write(pong.Bytes())
			}
		}
		_ = binary.BigEndian
	}()

	res := probeMinecraftSLP("127.0.0.1", port)
	<-done
	if !res.OK {
		t.Fatalf("expected SLP ping to succeed, got error=%q", res.Error)
	}
	if res.Version != "Paper 1.21.4" || res.PlayersOnline != 3 || res.PlayersMax != 20 || res.MOTD != "Emerald Craft" {
		t.Fatalf("unexpected SLP result: %+v", res)
	}
}
