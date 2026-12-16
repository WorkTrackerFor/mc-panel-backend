import { useState, type FormEvent } from 'react';
import { Check, FolderOpen, ImageUp, Plus, Radar, Server, Settings2, Trash2 } from 'lucide-react';
import { api, req } from './services';

export type ServerSummary = {
  id: string;
  name: string;
  directory: string;
  active: boolean;
  running: boolean;
  ready: boolean;
  logo_data_url?: string;
  has_minecraft_icon?: boolean;
  deletable: boolean;
};

type Props = { servers: ServerSummary[]; refresh: () => void; onSelect: (id: string) => void };

export default function ServersPage({ servers, refresh, onSelect }: Props) {
  const [name, setName] = useState('');
  const [busy, setBusy] = useState(false);
  const [discovering, setDiscovering] = useState(false);
  const [message, setMessage] = useState('');
  const [error, setError] = useState('');

  async function createServer(event: FormEvent) {
    event.preventDefault();
    if (!name.trim()) return;
    setBusy(true); setError(''); setMessage('');
    try {
      const created = await api<ServerSummary>('/servers', req('POST', { name: name.trim() }));
      setName(''); setMessage(`Created ${created.name}. Select it, then upload a server JAR in File Manager.`);
      refresh();
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }

  async function discoverServers() {
    setDiscovering(true); setError(''); setMessage('');
    try {
      const result = await api<{ added: number }>('/servers/discover', req('POST'));
      setMessage(result.added ? `Found and added ${result.added} server folder(s).` : 'No new server folders with a .jar file were found.');
      refresh();
    } catch (e) { setError((e as Error).message); }
    finally { setDiscovering(false); }
  }

  async function uploadLogo(server: ServerSummary, file?: File) {
    if (!file) return;
    if (!['image/png', 'image/jpeg', 'image/gif'].includes(file.type) || file.size > 2 * 1024 * 1024) {
      setError('Choose a PNG, JPEG, or GIF image under 2 MB.'); return;
    }
    setError('');
    try {
      const dataUrl = await new Promise<string>((resolve, reject) => {
        const reader = new FileReader();
        reader.onload = () => typeof reader.result === 'string' ? resolve(reader.result) : reject(new Error('Could not read image'));
        reader.onerror = () => reject(new Error('Could not read image'));
        reader.readAsDataURL(file);
      });
      await api('/server/icon', req('POST', { id: server.id, data_url: dataUrl, sync_panel_logo: true }));
      setMessage(`Updated panel logo and 64×64 Minecraft server-icon.png for ${server.name}.`); refresh();
    } catch (e) { setError((e as Error).message); }
  }

  async function deleteServer(server: ServerSummary) {
    if (server.active) { setError('Switch to another server before deleting this one.'); return; }
    if (!confirm(`Permanently delete ${server.name} and every file in its folder? This cannot be undone.`)) return;
    const typed = prompt(`Type “${server.name}” to confirm deleting this server and its files.`);
    if (typed !== server.name) { if (typed !== null) setError('The server name did not match; nothing was deleted.'); return; }
    setError(''); setMessage('');
    try {
      await api('/servers', req('DELETE', { id: server.id, confirm_name: typed }));
      setMessage(`${server.name} and its server folder were deleted.`); refresh();
    } catch (e) { setError((e as Error).message); }
  }

  return <div className="servers-page">
    <article className="server-list-panel">
      <div className="section-title"><div><small>YOUR SERVERS</small><h2>Your worlds</h2></div><div className="server-list-actions"><span className="server-count">{servers.length} {servers.length === 1 ? 'server' : 'servers'}</span><button className="discover-button" onClick={() => void discoverServers()} disabled={discovering}><Radar size={15} className={discovering ? 'spin' : ''} />{discovering ? 'Scanning…' : 'Auto-detect'}</button></div></div>
      {servers.length === 0 && <div className="empty"><Server size={24} />No servers have been configured yet.</div>}
      <div className="server-grid">{servers.map((server) => <article className={`server-card ${server.active ? 'selected' : ''}`} key={server.id}>
        <div className="server-card-top"><span className="server-card-icon">{server.logo_data_url ? <img className="server-logo-image" src={server.logo_data_url} alt={`${server.name} logo`} /> : <Server size={19} />}</span>
          <div className="server-badges-row">
            {server.has_minecraft_icon && <span className="mc-icon-pill">64×64 MC ICON</span>}
            {server.active && <span className="active-badge"><Check size={12} /> ACTIVE</span>}
          </div>
        </div>
        <h3>{server.name}</h3>
        <p className="server-dir"><FolderOpen size={13} /> {server.directory}</p>
        <div className="server-meta"><span className={server.running ? 'online-dot' : 'offline-dot'} />{server.running ? 'Running' : 'Stopped'}<span className="meta-separator">·</span>{server.ready ? 'JAR ready' : 'Upload server JAR'}</div>
        <div className="server-card-actions">
          <button className={server.active ? 'open-server-button' : 'primary'} onClick={() => onSelect(server.id)} disabled={server.running && !server.active}>
            {server.active ? 'Open Overview & MOTD' : 'Switch to server'}
          </button>
          <label className="server-logo-control" title="Upload PNG/JPEG/GIF (updates panel logo & 64×64 server-icon.png)"><ImageUp size={14} /><span>Logo</span><input hidden type="file" accept="image/png,image/jpeg,image/gif" onChange={(event) => { void uploadLogo(server, event.currentTarget.files?.[0]); event.currentTarget.value = ''; }} /></label>
          <button className="delete-server-button" title={server.active ? 'Switch to another server first' : !server.deletable ? 'Only folders inside the managed servers directory can be deleted' : 'Delete this server and its files'} disabled={server.active || server.running || !server.deletable} onClick={() => void deleteServer(server)}><Trash2 size={14} />Delete</button>
        </div>
      </article>)}</div>
      {message && <p className="success-note">{message}</p>}
      {error && <div className="errorbar">{error}</div>}
      <div className="server-note"><Settings2 size={15} /><span>Auto-detect scans direct child folders of the managed servers directory for a JAR. Uploading a logo automatically saves a 64×64 <code>server-icon.png</code> for Minecraft too.</span></div>
    </article>

    <article className="create-server-panel">
      <div className="create-icon"><Plus size={20} /></div>
      <div><small>NEW WORLD</small><h2>Start a fresh server</h2><p>Create an isolated folder, select it, then upload your server JAR and files.</p></div>
      <form onSubmit={createServer} className="create-server-form">
        <label className="field">Give this world a name<input value={name} onChange={(e) => setName(e.target.value)} placeholder="e.g. Emerald SMP" maxLength={64} /></label>
        <button className="primary create-world-button" disabled={busy || !name.trim()}><Plus size={15} />{busy ? 'Building folder…' : 'Create world folder'}</button>
      </form>
    </article>
  </div>;
}
