import { useCallback, useEffect, useRef, useState } from 'react';
import {
  Activity, Archive, Command, FileText, Folder, HardDrive, LayoutDashboard, LogOut,
  Menu, Play, RefreshCw, RotateCcw, Send, Server, Settings, Shield, Square, Terminal, Users,
} from 'lucide-react';
import { api, req, websocket } from './services';
import FileManager from './FileManager';
import BackupManager from './BackupManager';
import SettingsPage from './SettingsPage';
import ServersPage, { type ServerSummary } from './ServersPage';
import LogsPage, { type ConsoleLog } from './LogsPage';
import PlayersPage from './PlayersPage';

type Page = 'Servers' | 'Overview' | 'Console' | 'Log' | 'Players' | 'File Manager' | 'Backups' | 'Settings';
type Event = { type?: string; timestamp?: string; data?: any };

export default function App() {
  const [auth, setAuth] = useState<boolean | null>(null);
  const [password, setPassword] = useState('');
  const [page, setPage] = useState<Page>('Servers');
  const [status, setStatus] = useState<any>();
  const [events, setEvents] = useState<Event[]>([]);
  const [logs, setLogs] = useState<ConsoleLog[]>([]);
  const [servers, setServers] = useState<ServerSummary[]>([]);
  const [live, setLive] = useState(false);
  const [error, setError] = useState('');
  const [command, setCommand] = useState('');
  const [mobile, setMobile] = useState(false);
  const consoleRef = useRef<HTMLDivElement>(null);
  const followConsole = useRef(true);
  const logKeys = useRef<Set<string>>(new Set());

  const refresh = useCallback(() => {
    api<any>('/server/status').then(setStatus).catch((e) => setError(e.message));
  }, []);
  const refreshServers = useCallback(() => {
    api<ServerSummary[]>('/servers').then(setServers).catch((e) => setError(e.message));
  }, []);
  const refreshLogs = useCallback(async () => {
    try {
      const stored = await api<ConsoleLog[]>('/server/logs');
      setLogs((current) => {
        const merged = mergeLogs(stored, current);
        logKeys.current = new Set(merged.map(logKey));
        return merged;
      });
    } catch (e) {
      setError((e as Error).message);
    }
  }, []);

  useEffect(() => {
    api<unknown>('/auth/me').then(() => setAuth(true)).catch(() => setAuth(false));
  }, []);
  useEffect(() => {
    if (!auth) return;
    refresh(); refreshServers(); refreshLogs();
    const socket = websocket((event: Event) => {
      if (event.type === 'console.log' && event.data) {
        const entry = event.data as ConsoleLog;
        const normalized = { ...entry, timestamp: entry.timestamp || event.timestamp || new Date().toISOString() };
        setLogs((current) => {
          const key = logKey(normalized);
          if (logKeys.current.has(key)) return current;
          logKeys.current.add(key);
          return [...current, normalized];
        });
      } else {
        setEvents((current) => [...current, event].slice(-500));
      }
      if (event.type?.startsWith('server.') || event.type === 'stats.update') {
        refresh();
        if (event.type === 'server.selected') refreshServers();
      }
    }, setLive);
    return () => socket.close();
  }, [auth, refresh, refreshLogs, refreshServers]);
  useEffect(() => {
    if (page === 'Servers') refreshServers();
  }, [page, refreshServers]);
  useEffect(() => {
    const terminal = consoleRef.current;
    if (page === 'Console' && terminal && followConsole.current) {
      terminal.scrollTop = terminal.scrollHeight;
    }
  }, [logs.length, page]);

  const selectServer = async (id: string) => {
    try {
      await api('/servers/select', req('POST', { id }));
      await refreshServers(); refresh(); setPage('Overview'); setError('');
    } catch (e) { setError((e as Error).message); }
  };
  const post = async (action: string) => {
    try {
      if (action === 'kill' && !confirm('Force stop? Unsaved progress may be lost.')) return;
      await api(`/server/${action}${action === 'kill' ? '?confirm=true' : ''}`, req('POST'));
      refresh();
    } catch (e) { setError((e as Error).message); }
  };

  if (auth === null) return <div className="center">Connecting…</div>;
  if (!auth) return <div className="center"><form className="login" onSubmit={async (e) => {
    e.preventDefault();
    try { await api('/auth/login', req('POST', { password })); setAuth(true); setError(''); }
    catch (e) { setError((e as Error).message); }
  }}>
    <div className="brand"><Command /> MC <b>PANEL</b></div>
    <small>PRIVATE SERVER CONTROL</small><h1>Welcome back</h1>
    <p>Sign in to manage your Minecraft servers.</p>
    <input type="password" placeholder="Panel password" value={password} onChange={(e) => setPassword(e.target.value)} />
    <button className="primary">Sign in →</button>
    {error && <p className="error">{error}</p>}
    <footer><Shield size={14} /> Private access · Tailscale</footer>
  </form></div>;

  const nav = [
    { name: 'Servers' as Page, icon: Server }, { name: 'Overview' as Page, icon: LayoutDashboard },
    { name: 'Console' as Page, icon: Terminal }, { name: 'Log' as Page, icon: FileText },
    { name: 'Players' as Page, icon: Users }, { name: 'File Manager' as Page, icon: Folder },
    { name: 'Backups' as Page, icon: Archive },
    { name: 'Settings' as Page, icon: Settings },
  ];
  const activeServer = servers.find((server) => server.active);
  const title = activeServer?.name || 'Minecraft Server';

  return <div className="layout">
    <aside className={mobile ? 'show' : ''}>
      <div className="brand"><span className="logo"><Command /></span> MC <b>PANEL</b></div>
      <button className="server server-picker" onClick={() => { setPage('Servers'); setMobile(false); }}>
        {activeServer?.logo_data_url ? <img className="server-picker-logo" src={activeServer.logo_data_url} alt="" /> : <i className={status?.running ? 'on' : ''} />}
        <span><b>{title}</b><small>{status?.running ? 'Online' : 'Offline'} · Manage servers</small></span>
      </button>
      <small className="navtitle">CONTROL ROOM</small>
      {nav.map(({ name, icon: Icon }) => <button className={`nav ${page === name ? 'active' : ''}`} onClick={() => {
        setPage(name); setMobile(false); setError('');
      }} key={name}><Icon size={17} />{name}</button>)}
      <div className="bottom">
        <button className="nav" onClick={async () => { await api('/auth/logout', req('POST')).catch(() => {}); setAuth(false); }}>
          <LogOut size={17} />Logout
        </button>
        <small><Shield size={13} /> Tailscale private network</small>
      </div>
    </aside>
    {mobile && <div className="shade" onClick={() => setMobile(false)} />}
    <main>
      <header>
        <button className="hamb" onClick={() => setMobile(true)}><Menu size={17} /></button>
        <span>{title}　/　<b>{page}</b></span>
        <span>{live ? '● Realtime connected' : '◌ Connecting'}</span>
      </header>
      <section>
        <div className="heading">
          <div><small>SERVER CONTROL PANEL</small><h1>{page}</h1>
            <p>{pageDescription(page, title)}</p>
          </div>
          {page === 'Overview' && <div className="actions">
            <button className="primary" disabled={status?.running} onClick={() => post('start')}><Play size={14} />Start</button>
            <button onClick={() => post('stop')} disabled={!status?.running}><Square size={14} />Stop</button>
            <button onClick={() => post('restart')} disabled={!status?.running}><RotateCcw size={14} />Restart</button>
            <button title="Refresh status" onClick={refresh}><RefreshCw size={14} /></button>
          </div>}
          {page === 'Log' && <div className="actions"><button onClick={refreshLogs}><RefreshCw size={14} />Refresh</button></div>}
        </div>
        {error && <div className="errorbar">{error}<button onClick={() => setError('')}>×</button></div>}
        {page === 'Servers' && <ServersPage servers={servers} refresh={refreshServers} onSelect={selectServer} />}
        {page === 'Overview' && <>
          <article className="status"><Server /><b>Server is {status?.running ? 'online' : 'offline'}</b>
            <span className={status?.running ? 'green' : ''}>{status?.running ? 'RUNNING' : 'STOPPED'}</span></article>
          {status?.memory_warning && <article className="warn"><HardDrive />{status.memory_warning}</article>}
          <div className="cards">{[
            ['Minecraft CPU', status?.minecraft_cpu_percent === undefined ? '—' : `${status.minecraft_cpu_percent}%`, Activity],
            ['Minecraft RAM', bytes(status?.minecraft_ram_bytes), HardDrive],
            ['System RAM', bytes(status?.system_ram_bytes), HardDrive],
            ['TPS · 1 minute', status?.tps_1m === undefined ? '—' : Number(status.tps_1m).toFixed(1), Activity],
            ['Players', status?.players ?? 'See roster', Server],
          ].map(([label, value, Icon]: any) => <article key={label} className={label === 'Players' ? 'clickable-card' : ''} onClick={() => { if (label === 'Players') setPage('Players'); }}><small>{label}</small><h2>{value}</h2><small>{label === 'Players' ? 'Open player roster' : 'Backend data'}</small></article>)}</div>
          <div className="columns">
            <article><h3>Runtime</h3><Info label="Uptime" value={status?.uptime_seconds === undefined ? '—' : `${Math.floor(status.uptime_seconds / 60)} min`} />
              <Info label="PID" value={status?.pid || '—'} /><Info label="Available memory" value={bytes(status?.available_ram_bytes)} /></article>
            <article><h3>Recent events</h3>{events.slice(-5).reverse().map((event, i) => <Info key={i} label={event.type || 'Event'} value={event.data?.message || event.timestamp || 'Received'} />)}</article>
          </div>
        </>}
        {page === 'Console' && <article><h3><Terminal /> Live console</h3>
          <div className="terminal" ref={consoleRef} onScroll={(event) => {
            const element = event.currentTarget;
            followConsole.current = element.scrollHeight - element.scrollTop - element.clientHeight < 32;
          }}>{logs.map((entry, i) => <div className={`console-line log-${entry.level}`} key={`${entry.timestamp}-${entry.server_id || ''}-${i}`}>
            <small>{new Date(entry.timestamp).toLocaleString()}</small> {entry.message}</div>)}</div>
          <form className="command" onSubmit={async (e) => {
            e.preventDefault();
            try { await api('/server/command', req('POST', { command })); setCommand(''); }
            catch (e) { setError((e as Error).message); }
          }}><span>&gt;</span><input value={command} onChange={(e) => setCommand(e.target.value)} placeholder="Minecraft command" />
            <button className="primary"><Send size={15} />Send</button></form>
        </article>}
        {page === 'Log' && <LogsPage logs={logs} onRefresh={refreshLogs} />}
        {page === 'Players' && <PlayersPage />}
        {page === 'File Manager' && <FileManager />}
        {page === 'Backups' && <BackupManager />}
        {page === 'Settings' && <SettingsPage />}
      </section>
    </main>
  </div>;
}

function pageDescription(page: Page, server: string) {
  const descriptions: Record<Page, string> = {
    Servers: 'Pick a world, scan for server folders, or spin up a fresh one.',
    Overview: `A quick pulse check for ${server}.`,
    Console: 'Live output from your Minecraft server.',
    Log: 'A full timeline plus a file for every server run.',
    Players: 'See the regulars, their stats, and server permissions.',
    'File Manager': 'Drop in a JAR, upload a folder, or edit server files.',
    Backups: 'Keep a safe copy of your server world and files.',
    Settings: 'Tune how this server starts and uses memory.',
  };
  return descriptions[page];
}

function Info({ label, value }: { label: string; value: unknown }) {
  return <div className="info"><span>{label}</span><b>{String(value)}</b></div>;
}
function logKey(log: ConsoleLog) {
  return `${log.timestamp}|${log.server_id || ''}|${log.message}`;
}
function mergeLogs(...groups: ConsoleLog[][]): ConsoleLog[] {
  const byKey = new Map<string, ConsoleLog>();
  for (const group of groups) for (const log of group) byKey.set(logKey(log), log);
  return [...byKey.values()].sort((a, b) => a.timestamp.localeCompare(b.timestamp));
}
function bytes(value?: number) {
  if (value === undefined) return '—';
  let n = value; let unit = 0; const units = ['B', 'KB', 'MB', 'GB'];
  while (n >= 1024 && unit < units.length - 1) { n /= 1024; unit++; }
  return `${n.toFixed(1)} ${units[unit]}`;
}
