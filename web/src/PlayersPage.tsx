import { useCallback, useEffect, useMemo, useState } from 'react';
import { Ban, Clock3, Crosshair, RefreshCw, Search, Shield, ShieldCheck, ShieldOff, Skull, UserRound, UserX, Users, X } from 'lucide-react';
import { api, req } from './services';

type Player = {
  name: string;
  uuid?: string;
  kills: number;
  player_kills: number;
  mob_kills: number;
  deaths: number;
  playtime_seconds: number;
  last_seen?: string;
  is_op: boolean;
  is_banned: boolean;
};

export default function PlayersPage() {
  const [players, setPlayers] = useState<Player[]>([]);
  const [search, setSearch] = useState('');
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);
  const [running, setRunning] = useState(false);
  const [selected, setSelected] = useState<Player | null>(null);
  const [notice, setNotice] = useState('');

  const refresh = useCallback(async () => {
    setLoading(true);
    try {
      const [nextPlayers, status] = await Promise.all([
        api<Player[]>('/players'), api<{ running: boolean }>('/server/status'),
      ]);
      setPlayers(nextPlayers); setRunning(status.running); setError('');
      setSelected((current) => current ? nextPlayers.find((player) => player.name === current.name) || current : null);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setLoading(false);
    }
  }, []);

  async function playerAction(action: 'op' | 'deop' | 'ban' | 'pardon' | 'kick') {
    if (!selected) return;
    if (!running) { setError('Start the server before changing player permissions.'); return; }
    let reason: string | null = '';
    if (action === 'ban' || action === 'kick') reason = prompt(`Optional reason for ${action}ing ${selected.name}:`, action === 'ban' ? 'Banned by server admin' : '');
    if (reason === null) return;
    const cleanReason = reason.replace(/[\\r\\n]+/g, ' ').replace(/\\s+/g, ' ').trim();
    const command = action === 'op' || action === 'deop' || action === 'pardon'
      ? `${action} ${selected.name}`
      : `${action} ${selected.name}${cleanReason ? ` ${cleanReason}` : ''}`;
    if (!confirm(`Send “${command}” to the Minecraft server?`)) return;
    try {
      await api('/server/command', req('POST', { command }));
      setNotice(`Sent ${action} for ${selected.name}. The server will update the player list.`);
      window.setTimeout(() => { void refresh(); }, 700);
    } catch (e) { setError((e as Error).message); }
  }

  useEffect(() => { void refresh(); }, [refresh]);

  const visible = useMemo(() => {
    const query = search.trim().toLowerCase();
    return players.filter((player) => !query || player.name.toLowerCase().includes(query));
  }, [players, search]);
  const totalKills = players.reduce((sum, player) => sum + player.kills, 0);
  const totalDeaths = players.reduce((sum, player) => sum + player.deaths, 0);

  return <div className="players-page">
    <div className="player-summary">
      <article><small>KNOWN PLAYERS</small><h2><Users size={18} />{players.length}</h2><span>Names found in server history and player data</span></article>
      <article><small>TOTAL KILLS</small><h2><Crosshair size={18} />{totalKills.toLocaleString()}</h2><span>Mob and player kills combined</span></article>
      <article><small>TOTAL DEATHS</small><h2><Skull size={18} />{totalDeaths.toLocaleString()}</h2><span>From Minecraft player stats</span></article>
    </div>

    <article className="players-panel">
      <div className="players-toolbar">
        <div><small>PLAYER HISTORY</small><h2>Players</h2><p>Kill, death and playtime stats are read from this server’s Minecraft data.</p></div>
        <button onClick={() => void refresh()} disabled={loading}><RefreshCw size={14} className={loading ? 'spin' : ''} />Refresh</button>
      </div>
      <label className="log-search"><Search size={15} /><input value={search} onChange={(e) => setSearch(e.target.value)} placeholder="Search players" /><span>{visible.length} / {players.length}</span></label>
      {error && <div className="errorbar">{error}</div>}
      <div className="players-table-wrap">
        <table className="players-table">
          <thead><tr><th>Player</th><th>Kills</th><th>Deaths</th><th>Playtime</th><th>Last seen</th></tr></thead>
          <tbody>
            {visible.map((player) => <tr key={player.uuid || player.name} className="player-row" tabIndex={0} onClick={() => { setSelected(player); setNotice(''); setError(''); }} onKeyDown={(event) => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); setSelected(player); setNotice(''); setError(''); } }}>
              <td><b>{player.name}</b><span className="player-badges">{player.is_op && <em className="player-op"><ShieldCheck size={11} />OP</em>}{player.is_banned && <em className="player-banned"><Ban size={11} />BANNED</em>}</span>{player.uuid && <small>{player.uuid}</small>}</td>
              <td>{player.kills.toLocaleString()}<small>{player.player_kills.toLocaleString()} player · {player.mob_kills.toLocaleString()} mob</small></td>
              <td>{player.deaths.toLocaleString()}</td>
              <td><span className="playtime"><Clock3 size={13} />{formatDuration(player.playtime_seconds)}</span></td>
              <td>{player.last_seen ? new Date(player.last_seen).toLocaleString() : '—'}</td>
            </tr>)}
            {!loading && visible.length === 0 && <tr><td colSpan={5} className="players-empty">{players.length ? 'No players match your search.' : 'No players found yet. Join history is collected from Minecraft logs; stats are read from the server stats folder.'}</td></tr>}
            {loading && players.length === 0 && <tr><td colSpan={5} className="players-empty">Loading player data…</td></tr>}
          </tbody>
        </table>
      </div>
      <p className="players-footnote">Select a player to view stats and manage permissions. Minecraft data must still contain a player’s cache, stats, or log history for them to appear.</p>
    </article>
    {selected && <div className="player-modal-backdrop" onMouseDown={(event) => { if (event.target === event.currentTarget) setSelected(null); }}>
      <article className="player-modal" role="dialog" aria-modal="true" aria-label={`${selected.name} player details`}>
        <div className="player-modal-head"><span className="player-avatar"><UserRound size={23} /></span><div><small>PLAYER PROFILE</small><h2>{selected.name}</h2><div className="player-badges">{selected.is_op && <em className="player-op"><ShieldCheck size={11} />OP</em>}{selected.is_banned && <em className="player-banned"><Ban size={11} />BANNED</em>}</div></div><button className="icon" aria-label="Close" onClick={() => setSelected(null)}><X size={17} /></button></div>
        <div className="player-detail-stats"><div><small>KILLS</small><b>{selected.kills.toLocaleString()}</b></div><div><small>DEATHS</small><b>{selected.deaths.toLocaleString()}</b></div><div><small>PLAYTIME</small><b>{formatDuration(selected.playtime_seconds)}</b></div></div>
        <div className="player-permission"><Shield size={16} /><div><b>Permissions & moderation</b><small>{running ? 'Actions are sent to the live server console.' : 'Start the server to use player actions.'}</small></div></div>
        {notice && <div className="player-notice">{notice}</div>}{error && <div className="errorbar">{error}</div>}
        <div className="player-actions">
          <button className={selected.is_op ? 'action-muted' : 'action-purple'} disabled={!running} onClick={() => void playerAction(selected.is_op ? 'deop' : 'op')}><ShieldCheck size={15} />{selected.is_op ? 'Remove operator' : 'Make operator'}</button>
          <button className="action-amber" disabled={!running || selected.is_banned} onClick={() => void playerAction('ban')}><Ban size={15} />Ban player</button>
          {selected.is_banned && <button className="action-purple" disabled={!running} onClick={() => void playerAction('pardon')}><ShieldOff size={15} />Unban player</button>}
          <button className="action-muted" disabled={!running} onClick={() => void playerAction('kick')}><UserX size={15} />Kick from server</button>
        </div>
        <small className="action-warning">Server permission changes take effect through Minecraft’s own operator and ban lists.</small>
      </article>
    </div>}
  </div>;
}

function formatDuration(seconds: number) {
  if (!seconds) return '0m';
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days) return `${days}d ${hours}h`;
  if (hours) return `${hours}h ${minutes}m`;
  return `${minutes}m`;
}
