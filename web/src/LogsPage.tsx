import { useCallback, useEffect, useMemo, useState } from 'react';
import { Download, FileClock, RefreshCw, Search, ShieldAlert } from 'lucide-react';
import { api } from './services';

export type ConsoleLog = {
  timestamp: string;
  level: string;
  message: string;
  server_id?: string;
  server_name?: string;
};

type SessionLog = { name: string; size: number; modified: string; running: boolean };
type Props = { logs: ConsoleLog[]; onRefresh: () => void };

export default function LogsPage({ logs, onRefresh }: Props) {
  const [filter, setFilter] = useState<'all' | 'errors'>('all');
  const [search, setSearch] = useState('');
  const [sessions, setSessions] = useState<SessionLog[]>([]);
  const [sessionError, setSessionError] = useState('');
  const refreshSessions = useCallback(async () => {
    try { setSessions(await api<SessionLog[]>('/server/log-sessions')); setSessionError(''); }
    catch (e) { setSessionError((e as Error).message); }
  }, []);
  useEffect(() => { void refreshSessions(); }, [refreshSessions]);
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
    <div className="session-logs-panel">
      <div className="session-logs-heading"><div><small>RUN ARCHIVE</small><h3><FileClock size={17} />Session files</h3><p>One downloadable log per server start-to-stop run.</p></div><button onClick={() => void refreshSessions()}><RefreshCw size={14} />Refresh files</button></div>
      {sessionError && <p className="session-error">{sessionError}</p>}
      {sessions.length === 0 ? <div className="session-empty">No session files yet. Start the server to create one.</div> : <div className="session-log-list">{sessions.slice().sort((a, b) => b.modified.localeCompare(a.modified)).map((session) => <div className="session-log-row" key={session.name}>
        <span className="session-log-icon"><FileClock size={16} /></span><span className="session-log-name"><b>{session.name}</b><small>{session.running ? 'RUNNING NOW' : new Date(session.modified).toLocaleString()} · {formatSize(session.size)}</small></span>
        <a className="session-download" href={`/api/v1/server/log-sessions/download?name=${encodeURIComponent(session.name)}`}><Download size={14} />Download</a>
      </div>)}</div>}
    </div>
  </article>;
}

function formatSize(bytes: number) {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}
