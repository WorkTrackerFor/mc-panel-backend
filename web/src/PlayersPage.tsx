import { useCallback, useEffect, useMemo, useState } from 'react';
import { Clock3, Crosshair, RefreshCw, Search, Skull, Users } from 'lucide-react';
import { api } from './services';

type Player = {
  name: string;
  uuid?: string;
  kills: number;
  player_kills: number;
  mob_kills: number;
  deaths: number;
  playtime_seconds: number;
  last_seen?: string;
};

export default function PlayersPage() {
  const [players, setPlayers] = useState<Player[]>([]);
  const [search, setSearch] = useState('');
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);

  const refresh = useCallback(async () => {
    setLoading(true);
    try {
      setPlayers(await api<Player[]>('/players'));
      setError('');
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setLoading(false);
    }
  }, []);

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
            {visible.map((player) => <tr key={player.uuid || player.name}>
              <td><b>{player.name}</b>{player.uuid && <small>{player.uuid}</small>}</td>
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
      <p className="players-footnote">Minecraft’s server data must still contain a player’s user cache, stats, or log history for that player to be listed.</p>
    </article>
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
