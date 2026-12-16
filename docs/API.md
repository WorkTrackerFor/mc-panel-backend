# API reference (current implementation)

Base path: `/api/v1`. JSON responses use `{ "success": true, "data": ... }`; errors use `{ "success": false, "error": { "code": "...", "message": "..." } }`. Authenticated writes require the CSRF token returned by login in `X-CSRF-Token`.

- `POST /auth/login` JSON `{password}`; `POST /auth/logout`; `GET /auth/me`.
- `GET /servers` lists registered servers. `POST /servers` JSON `{name}` creates a dedicated directory under the configured servers root. `POST /servers/select` JSON `{id}` switches the active server; switching is rejected while its process is running. Only one Minecraft process is managed at a time.
- `GET /server/status`; `POST /server/start|stop|restart|kill|command`. Kill requires `?confirm=true`; command JSON is `{command}`.
- `GET /server/logs` returns the complete persistent console history, including available pre-panel Minecraft `logs/*.log` and `logs/*.log.gz` files imported on startup. `limit` and `offset` are optional for paging; no history-retention cap is applied. Process stdout/stderr and detected warning/error lines are recorded.
- `GET /players` returns players found in the active server's `usercache.json`, player stats, server logs, and stored console history. Kill totals combine mob and player kills; Minecraft playtime ticks are converted to seconds. Deleted source logs/cache/stats cannot be reconstructed.
- `GET /config`; `PUT /config` updates the active server's Java executable, JAR name and JVM arguments. Server profiles are preserved and cannot be changed through this settings endpoint.
- `GET /files?path=relative`; `DELETE /files?path=relative`; `GET /files/read?path=relative`; `PUT /files/write` JSON `{path,content}`; `POST /files/upload?path=relative` multipart field `file`, optional `relative_path` for folder uploads (512 MiB per-file request cap). The web UI supports individual/multiple files and whole folders while preserving nested relative paths. `POST /files/extract` JSON `{path,destination}` extracts ZIP files under the active server root, with path traversal/symlink/special-file rejection, a 10,000-entry limit, and 2 GiB expansion limit. Existing files are not overwritten. Also `GET /files/download`, `POST /files/mkdir`, and `POST /files/rename`.
- `GET /backups`; `POST /backups` creates a streaming full-server ZIP excluding `backups/`; `GET /backups/download?id=...`; `DELETE /backups?id=...`.
- `GET /ws` is authenticated by the session cookie. Events include `console.log`, `server.started`, `server.stopped`, `server.crashed`, `server.selected`, and `stats.update`.

All server-file paths are relative to the selected server root and symlink components are rejected. Filesystem validation still has a documented symlink TOCTOU limitation; this remains a private prototype, not a security-audited production service. Consult `docs/openapi.yaml` cautiously; it is not yet a complete contract.
