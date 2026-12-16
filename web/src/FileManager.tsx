import { useEffect, useRef, useState, type DragEvent } from 'react';
import {
  Archive, ArrowDownToLine, ChevronRight, FileText, Folder, FolderPlus, MoreHorizontal,
  RefreshCw, Save, Trash2, Upload,
} from 'lucide-react';
import { api, req } from './services';

type Entry = { name: string; directory: boolean };

export default function FileManager() {
  const [path, setPath] = useState('');
  const [items, setItems] = useState<Entry[]>([]);
  const [selected, setSelected] = useState('');
  const [text, setText] = useState('');
  const [saved, setSaved] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [uploadStatus, setUploadStatus] = useState('');
  const [dragging, setDragging] = useState(false);
  const fileInput = useRef<HTMLInputElement>(null);
  const folderInput = useRef<HTMLInputElement>(null);

  async function load(nextPath: string) {
    try {
      setItems(await api<Entry[]>(`/files?path=${encodeURIComponent(nextPath)}`));
      setPath(nextPath); setSelected('');
    } catch (e) { setError((e as Error).message); }
  }
  useEffect(() => { load(''); }, []);

  async function open(name: string) {
    if (selected && text !== saved && !confirm('Discard unsaved changes?')) return;
    if (name === '..') {
      const parts = path.split('/').filter(Boolean); parts.pop(); await load(parts.join('/')); return;
    }
    const target = path ? `${path}/${name}` : name;
    try {
      const value = await api<{ content: string }>(`/files/read?path=${encodeURIComponent(target)}`);
      setSelected(name); setText(value.content); setSaved(value.content);
    } catch (e) { setError((e as Error).message); }
  }
  async function save() {
    try {
      await api('/files/write', req('PUT', { path: path ? `${path}/${selected}` : selected, content: text }));
      setSaved(text); setError('');
    } catch (e) { setError((e as Error).message); }
  }
  async function createFolder() {
    const name = prompt('New folder name');
    if (!name) return;
    try { await api('/files/mkdir', req('POST', { path: path ? `${path}/${name}` : name })); await load(path); }
    catch (e) { setError((e as Error).message); }
  }
  async function uploadFiles(files: FileList | File[]) {
    const queue = Array.from(files);
    if (!queue.length) return;
    setBusy(true); setError(''); setUploadStatus(`Uploading 0 of ${queue.length}…`);
    const failures: string[] = [];
    for (let i = 0; i < queue.length; i++) {
      const file = queue[i];
      setUploadStatus(`Uploading ${i + 1} of ${queue.length}: ${file.webkitRelativePath || file.name}`);
      const data = new FormData(); data.append('file', file, file.name);
      if (file.webkitRelativePath) data.append('relative_path', file.webkitRelativePath);
      try { await api(`/files/upload?path=${encodeURIComponent(path)}`, { method: 'POST', body: data }); }
      catch (e) { failures.push(`${file.name}: ${(e as Error).message}`); }
    }
    setBusy(false);
    setUploadStatus(failures.length ? `${queue.length - failures.length} uploaded; ${failures.length} failed.` : `${queue.length} file(s) uploaded.`);
    if (failures.length) setError(failures.slice(0, 4).join(' · '));
    await load(path);
  }
  async function extract(item: Entry) {
    const archivePath = path ? `${path}/${item.name}` : item.name;
    const defaultDestination = archivePath.replace(/\.zip$/i, '');
    const destination = prompt('Extract into this server-relative folder:', defaultDestination);
    if (destination === null) return;
    if (!confirm(`Extract ${item.name} into “${destination || 'server root'}”? Existing files will not be overwritten.`)) return;
    setBusy(true); setError(''); setUploadStatus(`Extracting ${item.name}…`);
    try {
      const result = await api<{ extracted: number }>('/files/extract', req('POST', { path: archivePath, destination }));
      setUploadStatus(`Extracted ${result.extracted} file(s).`); await load(path);
    } catch (e) { setError((e as Error).message); setUploadStatus(''); }
    finally { setBusy(false); }
  }
  async function rename(item: Entry) {
    const name = prompt('Rename to', item.name);
    if (!name || name === item.name) return;
    try {
      await api('/files/rename', req('POST', { from: path ? `${path}/${item.name}` : item.name, to: path ? `${path}/${name}` : name }));
      await load(path);
    } catch (e) { setError((e as Error).message); }
  }
  async function remove(item: Entry) {
    if (!confirm(`Delete ${item.name}${item.directory ? '/ and all contents' : ''}? This cannot be undone.`)) return;
    try {
      await api(`/files?path=${encodeURIComponent(path ? `${path}/${item.name}` : item.name)}`, { method: 'DELETE' });
      if (selected === item.name) setSelected('');
      await load(path);
    } catch (e) { setError((e as Error).message); }
  }
  function dropFiles(event: DragEvent<HTMLDivElement>) {
    event.preventDefault(); setDragging(false);
    if (event.dataTransfer.files.length) void uploadFiles(event.dataTransfer.files);
  }

  const crumbs = path.split('/').filter(Boolean);
  const dirty = !!selected && text !== saved;
  return <article className="fm-panel">
    <div className="fm-head"><div><h3>Server files</h3><p>Upload individual files or a folder, extract ZIPs, and edit text files.</p></div>
      <div className="actions">
        <label className="secondary upload"><Upload size={14} />Upload individual files<input ref={fileInput} hidden type="file" multiple onChange={(e) => {
          const files = e.currentTarget.files; if (files) void uploadFiles(files); e.currentTarget.value = '';
        }} /></label>
        <label className="secondary upload"><FolderPlus size={14} />Upload whole folder<input ref={(node) => {
          folderInput.current = node; if (node) node.setAttribute('webkitdirectory', '');
        }} hidden type="file" multiple onChange={(e) => {
          const files = e.currentTarget.files; if (files) void uploadFiles(files); e.currentTarget.value = '';
        }} /></label>
        <button onClick={createFolder}><FolderPlus size={14} />New folder</button>
        <button title="Refresh" onClick={() => load(path)}><RefreshCw size={14} /></button>
      </div>
    </div>
    <div className="breadcrumbs"><button onClick={() => load('')}>server root</button>{crumbs.map((crumb, index) => <span key={index}><ChevronRight size={13} /><button onClick={() => load(crumbs.slice(0, index + 1).join('/'))}>{crumb}</button></span>)}</div>
    {error && <div className="errorbar">{error}<button onClick={() => setError('')}>×</button></div>}
    {uploadStatus && <div className="upload-status">{uploadStatus}</div>}
    <div className="fm-grid">
      <div className={`fm-list ${dragging ? 'drop-active' : ''}`} onDragOver={(e) => { e.preventDefault(); setDragging(true); }} onDragLeave={() => setDragging(false)} onDrop={dropFiles}>
        <div className="drop-hint">Drop individual files here · use “Upload whole folder” to keep the folder structure</div>
        {path && <div className="file-row" onDoubleClick={() => open('..')}><span className="file-icon"><Folder size={16} /></span><b>..</b><small>Parent folder</small></div>}
        {items.map((item) => <div key={item.name} className={`file-row ${selected === item.name ? 'chosen' : ''}`} onDoubleClick={() => item.directory ? load(path ? `${path}/${item.name}` : item.name) : open(item.name)}>
          <span className="file-icon">{item.directory ? <Folder size={16} /> : <FileText size={16} />}</span><span className="file-name">{item.name}</span>
          <button className="icon" title="Download" disabled={item.directory} onClick={(e) => {
            e.stopPropagation(); location.href = `/api/v1/files/download?path=${encodeURIComponent(path ? `${path}/${item.name}` : item.name)}`;
          }}><ArrowDownToLine size={14} /></button>
          {!item.directory && item.name.toLowerCase().endsWith('.zip') && <button className="icon" title="Extract ZIP" disabled={busy} onClick={(e) => { e.stopPropagation(); void extract(item); }}><Archive size={14} /></button>}
          <button className="icon" title="Rename" onClick={(e) => { e.stopPropagation(); void rename(item); }}><MoreHorizontal size={15} /></button>
          <button className="icon danger" title="Delete" onClick={(e) => { e.stopPropagation(); void remove(item); }}><Trash2 size={14} /></button>
        </div>)}
        {items.length === 0 && <div className="empty">This directory is empty.</div>}
      </div>
      <div className="fm-editor">{selected ? <>
        <div className="editor-head"><div><FileText size={15} /><b>{selected}</b>{dirty && <span className="unsaved">Unsaved changes</span>}</div>
          <div className="actions"><button className="primary" onClick={save} disabled={!dirty || busy}><Save size={14} />Save</button></div></div>
        <textarea className="code-editor" spellCheck={false} value={text} onChange={(e) => setText(e.target.value)} onKeyDown={(e) => {
          if ((e.ctrlKey || e.metaKey) && e.key === 's') { e.preventDefault(); void save(); }
        }} />
        <small className="editor-hint">Plain-text editor · Ctrl+S to save · Review changes before saving</small>
      </> : <div className="empty editor-empty"><FileText size={22} /><span>Double-click a text file to edit it</span></div>}</div>
    </div>
  </article>;
}
