import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import {
  AlertTriangle, CheckCircle2, ImageUp, Palette, Radio, RefreshCw, Save, Trash2, Wifi, WifiOff,
} from 'lucide-react';
import { api, req } from './services';

export type ListingDiagnostic = {
  code: string;
  severity: 'error' | 'warning' | 'info' | string;
  message: string;
  fixable?: boolean;
};

export type SLPPingResult = {
  attempted: boolean;
  ok: boolean;
  latency_ms?: number;
  error?: string;
  version?: string;
  players_online: number;
  players_max: number;
  motd?: string;
  favicon?: string;
};

export type ServerListing = {
  server_id: string;
  server_name: string;
  running: boolean;
  properties_exists: boolean;
  motd: string;
  enable_status: boolean;
  enable_query: boolean;
  hide_online_players: boolean;
  server_port: number;
  server_ip: string;
  max_players: number;
  minecraft_icon_exists: boolean;
  minecraft_icon_valid: boolean;
  minecraft_icon_width?: number;
  minecraft_icon_height?: number;
  minecraft_icon_data_url?: string;
  panel_logo_data_url?: string;
  ping: SLPPingResult;
  diagnostics: ListingDiagnostic[];
};

const MC_COLORS: Record<string, string> = {
  '0': '#000000', '1': '#0000aa', '2': '#00aa00', '3': '#00aaaa',
  '4': '#aa0000', '5': '#aa00aa', '6': '#ffaa00', '7': '#aaaaaa',
  '8': '#555555', '9': '#5555ff', a: '#55ff55', b: '#55ffff',
  c: '#ff5555', d: '#ff55ff', e: '#ffff55', f: '#ffffff',
};

const SWATCH_CODES = [
  ['a', 'Green'], ['b', 'Aqua'], ['e', 'Yellow'], ['6', 'Gold'],
  ['c', 'Red'], ['d', 'Pink'], ['9', 'Blue'], ['f', 'White'],
  ['7', 'Gray'], ['2', 'Dark Green'], ['3', 'Cyan'], ['5', 'Purple'],
];

type Props = {
  serverRunning?: boolean;
  onUpdated?: () => void;
};

export default function MinecraftListingStudio({ serverRunning, onUpdated }: Props) {
  const [listing, setListing] = useState<ServerListing | null>(null);
  const [motd, setMotd] = useState('');
  const [convertAmpersand, setConvertAmpersand] = useState(true);
  const [enableStatus, setEnableStatus] = useState(true);
  const [maxPlayers, setMaxPlayers] = useState('20');
  const [serverPort, setServerPort] = useState('25565');
  const [hidePlayers, setHidePlayers] = useState(false);
  const [syncPanelLogo, setSyncPanelLogo] = useState(true);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [pinging, setPinging] = useState(false);
  const [uploadingIcon, setUploadingIcon] = useState(false);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const motdRef = useRef<HTMLTextAreaElement>(null);

  const syncForm = useCallback((data: ServerListing) => {
    setListing(data);
    setMotd(data.motd.replace(/§/g, '&'));
    setEnableStatus(data.enable_status);
    setMaxPlayers(String(data.max_players ?? 20));
    setServerPort(String(data.server_port ?? 25565));
    setHidePlayers(data.hide_online_players);
  }, []);

  const load = useCallback(async (withPing = true) => {
    if (withPing) setPinging(true);
    try {
      const data = await api<ServerListing>(`/server/listing?ping=${withPing ? '1' : '0'}`);
      syncForm(data);
      setError('');
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setLoading(false);
      setPinging(false);
    }
  }, [syncForm]);

  useEffect(() => {
    void load(true);
  }, [load, serverRunning]);

  function insertCode(code: string) {
    const el = motdRef.current;
    const token = `&${code}`;
    if (!el) {
      setMotd((cur) => cur + token);
      return;
    }
    const start = el.selectionStart ?? motd.length;
    const end = el.selectionEnd ?? motd.length;
    const next = motd.slice(0, start) + token + motd.slice(end);
    setMotd(next);
    window.requestAnimationFrame(() => {
      el.focus();
      el.setSelectionRange(start + token.length, start + token.length);
    });
  }

  async function saveListing(overrideEnableStatus?: boolean) {
    const parsedMax = Number(maxPlayers);
    const parsedPort = Number(serverPort);
    if (!Number.isInteger(parsedMax) || parsedMax < 1 || parsedMax > 100000) {
      setError('Max players must be a whole number between 1 and 100,000.');
      return;
    }
    if (!Number.isInteger(parsedPort) || parsedPort < 1 || parsedPort > 65535) {
      setError('Server port must be between 1 and 65535.');
      return;
    }
    const nextEnableStatus = overrideEnableStatus ?? enableStatus;
    setSaving(true);
    setError('');
    setNotice('');
    try {
      const updated = await api<ServerListing>('/server/listing', req('PUT', {
        motd,
        convert_ampersand: convertAmpersand,
        enable_status: nextEnableStatus,
        hide_online_players: hidePlayers,
        max_players: parsedMax,
        server_port: parsedPort,
      }));
      syncForm(updated);
      setNotice(updated.running
        ? 'Saved to server.properties. Restart the Minecraft server so the multiplayer list updates.'
        : 'Saved to server.properties.');
      onUpdated?.();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setSaving(false);
    }
  }

  async function uploadMinecraftIcon(file?: File) {
    if (!file) return;
    if (!['image/png', 'image/jpeg', 'image/gif'].includes(file.type)) {
      setError('Choose a PNG, JPEG, or GIF image for server-icon.png.');
      return;
    }
    if (file.size > 2 * 1024 * 1024) {
      setError('Image must be 2 MB or smaller.');
      return;
    }
    setUploadingIcon(true);
    setError('');
    setNotice('');
    try {
      const dataUrl = await new Promise<string>((resolve, reject) => {
        const reader = new FileReader();
        reader.onload = () => typeof reader.result === 'string' ? resolve(reader.result) : reject(new Error('Could not read image'));
        reader.onerror = () => reject(new Error('Could not read image'));
        reader.readAsDataURL(file);
      });
      const updated = await api<ServerListing>('/server/icon', req('POST', {
        data_url: dataUrl,
        sync_panel_logo: syncPanelLogo,
      }));
      syncForm(updated);
      setNotice(updated.running
        ? 'Wrote 64×64 server-icon.png. Restart Minecraft to serve the new icon in multiplayer.'
        : 'Wrote 64×64 server-icon.png to the server folder.');
      onUpdated?.();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setUploadingIcon(false);
    }
  }

  async function removeMinecraftIcon() {
    if (!confirm('Remove server-icon.png from this server folder?')) return;
    setUploadingIcon(true);
    setError('');
    setNotice('');
    try {
      const updated = await api<ServerListing>(`/server/icon${syncPanelLogo ? '?clear_panel_logo=1' : ''}`, { method: 'DELETE' });
      syncForm(updated);
      setNotice('Removed server-icon.png.');
      onUpdated?.();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setUploadingIcon(false);
    }
  }

  const ping = listing?.ping;
  const previewIcon = listing?.minecraft_icon_data_url || listing?.panel_logo_data_url || '';
  const previewStatusOnline = listing?.running ? (ping?.attempted ? ping.ok : enableStatus) : enableStatus;
  const previewPlayers = listing?.running && ping?.ok
    ? `${ping.players_online}/${ping.players_max}`
    : `0/${maxPlayers || '20'}`;

  return (
    <article className="listing-studio">
      <div className="listing-head">
        <div>
          <small>MINECRAFT SERVER LIST &amp; PING</small>
          <h3>MOTD, server-icon.png &amp; Connection Check</h3>
          <p>Edit how this server appears in Minecraft’s Multiplayer menu and diagnose why it shows “Can’t connect to server”.</p>
        </div>
        <div className="actions">
          <button onClick={() => void load(true)} disabled={pinging || loading} title="Ping server on localhost">
            <RefreshCw size={14} className={pinging ? 'spin' : ''} />
            {pinging ? 'Pinging…' : 'Test ping'}
          </button>
          <button className="primary" onClick={() => void saveListing()} disabled={saving || loading}>
            <Save size={14} />
            {saving ? 'Saving…' : 'Save listing'}
          </button>
        </div>
      </div>

      {listing?.diagnostics?.map((diag) => (
        <div key={diag.code} className={`diag-banner diag-${diag.severity}`}>
          <AlertTriangle size={16} />
          <span>{diag.message}</span>
          {diag.fixable && diag.code === 'STATUS_DISABLED' && (
            <button
              className="diag-fix-btn"
              disabled={saving}
              onClick={() => { setEnableStatus(true); void saveListing(true); }}
            >
              Enable status now
            </button>
          )}
        </div>
      ))}

      {notice && <div className="success-note">{notice}</div>}
      {error && <div className="errorbar">{error}<button onClick={() => setError('')}>×</button></div>}

      <div className="listing-preview-shell">
        <div className="mc-list-label">
          <span>MINECRAFT MULTIPLAYER PREVIEW</span>
          {listing?.running ? (
            ping?.ok ? (
              <span className="ping-pill ping-ok"><Wifi size={12} /> Ping OK · {ping.latency_ms ?? 0} ms · {ping.version || 'Java'}</span>
            ) : (
              <span className="ping-pill ping-bad"><WifiOff size={12} /> Status ping failed</span>
            )
          ) : (
            <span className="ping-pill ping-idle"><Radio size={12} /> Server stopped (preview mode)</span>
          )}
        </div>

        <div className="mc-server-row">
          <div className="mc-icon-frame">
            {previewIcon ? (
              <img src={previewIcon} alt="Minecraft server icon" />
            ) : (
              <div className="mc-default-icon" aria-label="Default Minecraft pack icon">64×64</div>
            )}
          </div>
          <div className="mc-server-body">
            <div className="mc-server-top">
              <strong className="mc-server-title">{listing?.server_name || 'Minecraft Server'}</strong>
              <div className="mc-server-right">
                <span className="mc-player-count">{previewStatusOnline ? previewPlayers : ''}</span>
                <span className={`mc-signal ${previewStatusOnline ? 'on' : 'off'}`} title={previewStatusOnline ? 'Pingable' : "Can't connect to server"}>
                  {previewStatusOnline ? (
                    <>
                      <i /><i /><i /><i /><i />
                    </>
                  ) : (
                    <b>✕</b>
                  )}
                </span>
              </div>
            </div>
            <div className="mc-motd-lines">
              {previewStatusOnline ? (
                renderMinecraftMOTD(motd || 'A Minecraft Server', convertAmpersand)
              ) : (
                <span style={{ color: '#aa0000' }}>Can&apos;t connect to server.</span>
              )}
            </div>
          </div>
        </div>
      </div>

      <div className="listing-grid">
        <div className="listing-col">
          <div className="motd-label-row">
            <label className="field-title" htmlFor="mc-motd-input">Server MOTD (2 lines max in server list)</label>
            <label className="inline-toggle">
              <input type="checkbox" checked={convertAmpersand} onChange={(e) => setConvertAmpersand(e.target.checked)} />
              <span>Convert <code>&amp;</code> color codes</span>
            </label>
          </div>
          <div className="mc-palette">
            <span className="palette-tag"><Palette size={12} /> Colors:</span>
            {SWATCH_CODES.map(([code, label]) => (
              <button
                key={code}
                type="button"
                className="swatch-btn"
                title={`${label} (&${code})`}
                onClick={() => insertCode(code)}
              >
                <span className="swatch-dot" style={{ background: MC_COLORS[code] }} />
                &amp;{code}
              </button>
            ))}
            <button type="button" className="swatch-btn" title="Bold (&l)" onClick={() => insertCode('l')}><b>&amp;l</b></button>
            <button type="button" className="swatch-btn" title="Italic (&o)" onClick={() => insertCode('o')}><i>&amp;o</i></button>
            <button type="button" className="swatch-btn" title="Reset (&r)" onClick={() => insertCode('r')}>&amp;r</button>
          </div>
          <textarea
            id="mc-motd-input"
            ref={motdRef}
            className="motd-textarea"
            rows={3}
            maxLength={512}
            value={motd}
            onChange={(e) => setMotd(e.target.value)}
            placeholder="&aWelcome to Survival&#10;&7Season 2 · Hosted on CachyOS"
          />

          <div className="listing-toggles">
            <label className="check-card">
              <input type="checkbox" checked={enableStatus} onChange={(e) => setEnableStatus(e.target.checked)} />
              <div>
                <b>Enable server list ping (<code>enable-status</code>)</b>
                <small>Must be ON for Minecraft to show green bars &amp; MOTD instead of “Can’t connect to server”.</small>
              </div>
            </label>
            <label className="check-card">
              <input type="checkbox" checked={hidePlayers} onChange={(e) => setHidePlayers(e.target.checked)} />
              <div>
                <b>Hide player hover list (<code>hide-online-players</code>)</b>
                <small>Keeps player names hidden when hovering over the player count.</small>
              </div>
            </label>
          </div>

          <div className="listing-mini-fields">
            <label className="field">
              Max players
              <input type="number" min={1} max={100000} value={maxPlayers} onChange={(e) => setMaxPlayers(e.target.value)} />
            </label>
            <label className="field">
              Server TCP port
              <input type="number" min={1} max={65535} value={serverPort} onChange={(e) => setServerPort(e.target.value)} />
            </label>
          </div>
        </div>

        <div className="listing-col icon-col">
          <div className="icon-studio-card">
            <div className="icon-preview-box">
              {listing?.minecraft_icon_data_url ? (
                <img src={listing.minecraft_icon_data_url} alt="server-icon.png" />
              ) : (
                <span>No icon</span>
              )}
            </div>
            <div className="icon-studio-meta">
              <small>MINECRAFT SERVER ICON</small>
              <h4><code>server-icon.png</code></h4>
              <p>
                {listing?.minecraft_icon_valid ? (
                  <span className="icon-valid"><CheckCircle2 size={13} /> Active 64×64 PNG in server folder</span>
                ) : listing?.minecraft_icon_exists ? (
                  <span className="icon-invalid"><AlertTriangle size={13} /> Invalid ({listing.minecraft_icon_width}×{listing.minecraft_icon_height}) — upload a new image to fix</span>
                ) : (
                  'Any PNG, JPEG, or GIF is auto-cropped & resized to exact 64×64 PNG for Minecraft.'
                )}
              </p>
              <label className="inline-toggle">
                <input type="checkbox" checked={syncPanelLogo} onChange={(e) => setSyncPanelLogo(e.target.checked)} />
                <span>Also set as panel server card logo</span>
              </label>
              <div className="icon-actions">
                <label className="primary icon-upload-btn">
                  <ImageUp size={14} />
                  {uploadingIcon ? 'Processing…' : 'Upload Minecraft logo'}
                  <input
                    hidden
                    type="file"
                    accept="image/png,image/jpeg,image/gif"
                    disabled={uploadingIcon}
                    onChange={(e) => {
                      void uploadMinecraftIcon(e.currentTarget.files?.[0]);
                      e.currentTarget.value = '';
                    }}
                  />
                </label>
                {listing?.minecraft_icon_exists && (
                  <button type="button" className="delete-server-button" disabled={uploadingIcon} onClick={() => void removeMinecraftIcon()}>
                    <Trash2 size={14} />
                    Remove
                  </button>
                )}
              </div>
            </div>
          </div>

          <div className="ping-help-box">
            <b>Still seeing “Can’t connect to server” in Minecraft?</b>
            <ul>
              <li>Keep <code>enable-status=true</code> above (turning it off hides ping while still allowing Join).</li>
              <li>Make sure <code>server-ip</code> in <code>server.properties</code> is empty (not <code>127.0.0.1</code>).</li>
              <li>Ensure TCP port <code>{serverPort || '25565'}</code> is open on CachyOS firewall / Tailscale (Java uses TCP for both ping and join).</li>
              <li>Restart the server after changing MOTD or uploading <code>server-icon.png</code>.</li>
            </ul>
          </div>
        </div>
      </div>
    </article>
  );
}

function renderMinecraftMOTD(input: string, parseAmpersand: boolean): ReactNode {
  const lines = input.split(/\r?\n/).slice(0, 2);
  return lines.map((line, lineIdx) => {
    const spans: ReactNode[] = [];
    let color = '#aaaaaa';
    let bold = false;
    let italic = false;
    let underline = false;
    let strike = false;
    let buffer = '';

    const flush = (key: string) => {
      if (!buffer) return;
      spans.push(
        <span
          key={key}
          style={{
            color,
            fontWeight: bold ? 700 : 400,
            fontStyle: italic ? 'italic' : 'normal',
            textDecoration: [underline ? 'underline' : '', strike ? 'line-through' : ''].filter(Boolean).join(' ') || 'none',
          }}
        >
          {buffer}
        </span>
      );
      buffer = '';
    };

    for (let i = 0; i < line.length; i++) {
      const ch = line[i];
      const next = line[i + 1]?.toLowerCase();
      const isPrefix = ch === '§' || (parseAmpersand && ch === '&');
      if (isPrefix && next && (MC_COLORS[next] || ['l', 'o', 'n', 'm', 'r', 'k'].includes(next))) {
        flush(`${lineIdx}-${i}`);
        if (MC_COLORS[next]) {
          color = MC_COLORS[next];
          bold = false; italic = false; underline = false; strike = false;
        } else if (next === 'l') {
          bold = true;
        } else if (next === 'o') {
          italic = true;
        } else if (next === 'n') {
          underline = true;
        } else if (next === 'm') {
          strike = true;
        } else if (next === 'r') {
          color = '#aaaaaa';
          bold = false; italic = false; underline = false; strike = false;
        }
        i++;
        continue;
      }
      buffer += ch;
    }
    flush(`${lineIdx}-end`);

    return (
      <div className="mc-motd-line" key={lineIdx}>
        {spans.length ? spans : '\u00A0'}
      </div>
    );
  });
}
