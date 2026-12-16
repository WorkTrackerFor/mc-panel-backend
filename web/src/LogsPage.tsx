import { useMemo, useState } from 'react';
import { Download, RefreshCw, Search, ShieldAlert } from 'lucide-react';

export type ConsoleLog = {
  timestamp: string;
  level: string;
  message: string;
  server_id?: string;
  server_name?: string;
};

type Props = { logs: ConsoleLog[]; onRefresh: () => void };

export default function LogsPage({ logs, onRefresh }: Props) {
  const [filter, setFilter] = useState<'all' | 'errors'>('all');
  const [search, setSearch] = useState('');
  const visible = useMemo(() => {
    const query = search.trim().toLowerCase();
    return logs.filter((log) => (filter === 'all' || log.level === 'error') &&
      (!query || `${log.message} ${log.server_name || ''} ${log.level}`.toLowerCase().includes(query)));
  }, [logs, filter, search]);

  function downloadLogs() {
    const text = visible.map((log) => `[${log.timestamp}] [${log.level.toUpperCase()}]${log.server_name ? ` [${log.server_name}]` : ''} ${log.message}`).join('\n');
    const url = URL.createObjectURL(new Blob([text], { type: 'text/plain;charset=utf-8' }));
    const anchor = document.createElement('a');
    anchor.href = url; anchor.download = 'mc-panel-console.log'; anchor.click();
    URL.revokeObjectURL(url);
  }

  return <article className="logs-panel">
    <div className="logs-toolbar">
      <div><small>COMPLETE SERVER HISTORY</small><h2>Console logs</h2><p>History is saved on the backend, includes earlier Minecraft log files, and survives panel restarts.</p></div>
      <div className="actions">
        <button className={filter === 'all' ? 'filter-active' : ''} onClick={() => setFilter('all')}>All</button>
        <button className={filter === 'errors' ? 'filter-active' : ''} onClick={() => setFilter('errors')}><ShieldAlert size={14} />Errors</button>
        <button title="Refresh logs" onClick={onRefresh}><RefreshCw size={14} />Refresh</button>
        <button title="Download visible logs" onClick={downloadLogs}><Download size={14} />Export</button>
      </div>
    </div>
    <label className="log-search"><Search size={15} /><input value={search} onChange={(e) => setSearch(e.target.value)} placeholder="Search messages or server names" /><span>{visible.length} / {logs.length}</span></label>
    <div className="terminal log-terminal">
      {visible.length === 0 ? <div className="empty">No matching console entries.</div> : visible.map((entry, index) => <div className={`log-entry log-${entry.level}`} key={`${entry.timestamp}-${entry.server_id || ''}-${index}`}>
        <time>{new Date(entry.timestamp).toLocaleString()}</time>
        <b className={`level-tag level-${entry.level}`}>{entry.level}</b>
        {entry.server_name && <span className="log-server">{entry.server_name}</span>}
        <span className="log-message">{entry.message}</span>
      </div>)}
    </div>
  </article>;
}
