#!/usr/bin/env bash
set -euo pipefail
systemctl --user disable --now mc-panel.service 2>/dev/null || true
rm -f "$HOME/.config/systemd/user/mc-panel.service" "$HOME/.local/bin/mc-panel"
systemctl --user daemon-reload
printf 'Removed MC Panel service and executable. Minecraft server files, backups, and panel config were preserved.\n'
printf 'If configured, remove Tailscale Serve manually with: tailscale serve reset\n'
