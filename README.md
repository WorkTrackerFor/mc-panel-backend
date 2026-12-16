# MC Panel — self-hosting only

This project is intended only for **personal self-hosting on Arch Linux or an Arch-based distribution such as CachyOS**. It is not a hosted service and must not be exposed as a public server panel. The Go backend embeds the React website and launches a local Minecraft Java server. Defaults remain `/home/h/Desktop/server`, `java`, `server.jar`, and `-Xms6656M -Xmx6656M -jar server.jar`; the existing heap is intentionally not reduced automatically.

To use it, install a compatible full JDK, run the included CachyOS installer on your own machine, set a panel password, and access it locally or through **Tailscale Serve**. See the install and update commands below. Do not use Tailscale Funnel, public binds, router port forwarding, or a public reverse proxy.

## CachyOS install / update

The runtime requires a **full Java JDK**, compatible with the Minecraft server (for Java 21, install OpenJDK 21; the current installer checks for both `java` and `javac`). On CachyOS:

```sh
sudo pacman -S jdk-openjdk
java -version
javac -version
```

Copy the `MC-Panel-CachyOS` transfer folder to the CachyOS machine. For a first install:

```sh
cd ~/Downloads/MC-Panel-CachyOS
chmod +x mc-panel scripts/install-cachyos.sh
./scripts/install-cachyos.sh
```

Choose a 12+ character panel password when prompted. The installer installs the user service and keeps the backend bound to `127.0.0.1:8787`. For private remote access, use Tailscale Serve only:

```sh
tailscale serve --bg http://127.0.0.1:8787
```

Do not use Funnel, public binds, router forwarding, or a public reverse proxy.

For an update, first stop Minecraft gracefully from the panel and verify it is offline. Then:

```sh
cd ~/Downloads/MC-Panel-CachyOS
systemctl --user stop mc-panel
install -Dm755 ./mc-panel "$HOME/.local/bin/mc-panel"
install -Dm644 ./systemd/mc-panel.service "$HOME/.config/systemd/user/mc-panel.service"
mkdir -p "$HOME/Desktop/servers"
systemctl --user daemon-reload
systemctl --user start mc-panel
systemctl --user status mc-panel
```

Refresh the existing Tailscale HTTPS/MagicDNS page and sign in again. Never delete or replace `~/.config/mc-panel/config.json`, the Minecraft server directory, or its backups. The installer prepares an empty `~/Desktop/servers` directory for future server profiles. The executable contains the website; Go and Node are build-time tools only and are not needed on CachyOS.

## Features

An animated server hub creates isolated server folders, auto-detects JARs under the managed servers folder, supports per-server PNG/JPEG logos, and can delete inactive managed servers after a typed confirmation. The panel includes a persistent full console history with error coloring, imported previous Minecraft logs, named per-run start-to-stop log files, a live Paper/Spigot TPS tile, and a player roster with clickable OP/deop/ban/unban/kick actions. It also supports multi-file and whole-folder uploads, safe ZIP extraction, text editing, Java/JVM settings, and full-server ZIP backups. Aggregate logs survive browser reloads and panel restarts and have no retention cap.

The Players page combines names from `usercache.json` and available current/rotated server logs with the Minecraft `stats/`, `ops.json`, and `banned-players.json` files. TPS is obtained by periodically querying the `tps` console command; this requires Paper/Spigot or another server implementation that supports that command. If old Minecraft logs, user-cache entries, or player stats were deleted before the panel was installed, those missing records cannot be reconstructed. Auto-detect scans direct child folders of the configured managed `servers` directory and adds folders containing a JAR.

## Development checks

```sh
cd web && npm ci && npm run build
cd ..
./scripts/sync-web.sh
gofmt -w cmd internal
go test ./...
go vet ./...
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o mc-panel-linux-amd64 ./cmd/panel
```

Use `scripts/install-cachyos.sh` only for the first install. The project is a self-hosted prototype, not a security-audited production product; filesystem race resistance, native CachyOS validation and independent security review remain outstanding. Keep the repository private unless you explicitly decide to publish it, and never commit panel credentials, server data, worlds, or backups.
