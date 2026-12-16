import { useEffect, useState } from 'react';
import { Archive, ArrowDownToLine, RefreshCw, Trash2 } from 'lucide-react';
import { api, req } from './services';

type Backup = { id: string; size_bytes: number; modified_at: string };

export default function BackupManager() {
  const [items, setItems] = useState<Backup[]>([]);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');

  async function load() {
    try {
      setItems(await api<Backup[]>('/backups'));
      setErr('');
    } catch (e) {
      setErr((e as Error).message);
    }
  }

  useEffect(() => {
    void load();
  }, []);

  async function create() {
    setBusy(true);
    setErr('');
    try {
      await api('/backups', req('POST', {}));
      await load();
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function remove(b: Backup) {
    if (!confirm(`Delete ${b.id} from the server backup folder?`)) return;
    try {
      await api('/backups?id=' + encodeURIComponent(b.id), { method: 'DELETE' });
      void load();
    } catch (e) {
      setErr((e as Error).message);
    }
  }

  function size(n: number) {
    if (!n) return '0 B';
    const units = ['B', 'KB', 'MB', 'GB'];
    let i = 0;
    while (n >= 1024 && i < 3) {
      n /= 1024;
      i++;
    }
    return `${n.toFixed(1)} ${units[i]}`;
  }

  return (
    <article className="fm-panel">
      <div className="fm-head">
        <div>
          <h3>Backups</h3>
          <p>ZIP snapshots are stored in the active server&apos;s <code>backups/</code> directory.</p>
          <p>Download a copy to your device for off-machine safekeeping.</p>
        </div>
        <div className="actions">
          <button onClick={() => void load()} title="Refresh"><RefreshCw size={14} /></button>
          <button className="primary" disabled={busy} onClick={() => void create()}>
            <Archive size={15} />
            {busy ? 'Creating…' : 'Create full backup'}
          </button>
        </div>
      </div>
      {err && <div className="errorbar">{err}</div>}
      {items.length ? (
        items.map((b) => (
          <div className="backup-row" key={b.id}>
            <span className="backup-icon"><Archive size={17} /></span>
            <span className="backup-name">
              <b>{b.id}</b>
              <small>{size(b.size_bytes)} · {new Date(b.modified_at).toLocaleString()}</small>
            </span>
            <a className="session-download" title="Download to this device" href={'/api/v1/backups/download?id=' + encodeURIComponent(b.id)} download={b.id}>
              <ArrowDownToLine size={15} />Download
            </a>
            <button className="icon danger" title="Delete local backup" onClick={() => void remove(b)}>
              <Trash2 size={15} />
            </button>
          </div>
        ))
      ) : (
        !busy && <div className="empty"><Archive size={22} /><span>No backups found</span></div>
      )}
    </article>
  );
}
