import { useState, type FormEvent } from 'react';
import { Check, FolderOpen, Plus, Server, Settings2 } from 'lucide-react';
import { api, req } from './services';

export type ServerSummary = {
  id: string;
  name: string;
  directory: string;
  active: boolean;
  running: boolean;
  ready: boolean;
};

type Props = { servers: ServerSummary[]; refresh: () => void; onSelect: (id: string) => void };

export default function ServersPage({ servers, refresh, onSelect }: Props) {
  const [name, setName] = useState('');
  const [busy, setBusy] = useState(false);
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

  return <div className="servers-page">
    <article className="server-list-panel">
      <div className="section-title"><div><small>YOUR SERVERS</small><h2>Existing servers</h2></div><span className="server-count">{servers.length} {servers.length === 1 ? 'server' : 'servers'}</span></div>
      {servers.length === 0 && <div className="empty"><Server size={24} />No servers have been configured yet.</div>}
      <div className="server-grid">{servers.map((server) => <article className={`server-card ${server.active ? 'selected' : ''}`} key={server.id}>
        <div className="server-card-top"><span className="server-card-icon"><Server size={19} /></span>
          {server.active && <span className="active-badge"><Check size={12} /> ACTIVE</span>}
        </div>
        <h3>{server.name}</h3>
        <p className="server-dir"><FolderOpen size={13} /> {server.directory}</p>
        <div className="server-meta"><span className={server.running ? 'online-dot' : 'offline-dot'} />{server.running ? 'Running' : 'Stopped'}<span className="meta-separator">·</span>{server.ready ? 'JAR ready' : 'Upload server JAR'}</div>
        <button className={server.active ? '' : 'primary'} onClick={() => onSelect(server.id)} disabled={server.running && !server.active}>
          {server.active ? 'Open control panel' : 'Switch to server'}
        </button>
      </article>)}</div>
      <div className="server-note"><Settings2 size={15} /><span>One Minecraft process is managed at a time. Stop the active server before switching to another.</span></div>
    </article>

    <article className="create-server-panel">
      <div className="create-icon"><Plus size={20} /></div>
      <div><small>ADD A SERVER</small><h2>Create new server</h2><p>Creates a dedicated server folder and adds it to this list. Upload the server’s JAR and other files after selecting it.</p></div>
      <form onSubmit={createServer} className="create-server-form">
        <label className="field">Server name<input value={name} onChange={(e) => setName(e.target.value)} placeholder="e.g. Survival" maxLength={64} /></label>
        <button className="primary" disabled={busy || !name.trim()}><Plus size={15} />{busy ? 'Creating…' : 'Create server'}</button>
      </form>
      {message && <p className="success-note">{message}</p>}
      {error && <div className="errorbar">{error}</div>}
    </article>
  </div>;
}
