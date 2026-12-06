import React, {useEffect, useState} from 'react';
import {createRoot} from 'react-dom/client';
import {Archive, Bookmark, FlaskConical, PanelsTopLeft, Layers, Moon, Palette, Search, Sun} from 'lucide-react';
import {WorkshopShell} from '@fpl/layout';
import '@fpl/theme/tokens.css';
import '@fpl/layout/style.css';
import {ComponentGallery, resolveComponent} from './ComponentGallery';
import {WorkshopCard, works} from './WorkshopCard';
import './style.css';

const tabs = [
  {page: 'workshops', label: '全部工坊', icon: Layers},
  {page: 'saved', label: '收藏', icon: Bookmark},
  {page: 'components', label: '组件展示', icon: PanelsTopLeft},
  {page: 'appearance', label: '外观', icon: Palette},
];
const shell = {
  definition: {id: 'design-preview', name: '未来道具研究所', icon: FlaskConical},
  shellConfig: {subtitle: 'Future Props Lab', navigation: tabs.map(t => ({...t, activePages: [t.page]}))},
};
function route() {
  const hash = location.hash.slice(1);
  if (hash.split('/')[0] === 'components') return 'components/' + resolveComponent(hash.split('/')[1]);
  return tabs.some(t => t.page === hash) ? hash : 'workshops';
}
function getSaved() {
  try { const value = JSON.parse(localStorage.getItem('fpl-preview-saved')); return Array.isArray(value) ? value : []; }
  catch { return []; }
}
function Preview() {
  const [path, setPath] = useState(route);
  const [page, component] = path.split('/');
  const [query, setQuery] = useState('');
  const [saved, setSaved] = useState(getSaved);
  const [theme, setTheme] = useState(() => localStorage.getItem('fpl-preview-theme') === 'dark' ? 'dark' : 'light');
  useEffect(() => {
    const changed = () => { setPath(route()); setQuery(''); };
    window.addEventListener('hashchange', changed);
    return () => window.removeEventListener('hashchange', changed);
  }, []);
  useEffect(() => { document.documentElement.dataset.theme = theme; localStorage.setItem('fpl-preview-theme', theme); }, [theme]);
  useEffect(() => { localStorage.setItem('fpl-preview-saved', JSON.stringify(saved)); }, [saved]);
  const go = next => { location.hash = next; };
  const toggle = id => setSaved(current => current.includes(id) ? current.filter(item => item !== id) : [...current, id]);
  const items = works.filter(([id, name, desc]) => (page !== 'saved' || saved.includes(id)) && (id+name+desc).toLowerCase().includes(query.trim().toLowerCase()));
  return <WorkshopShell module={shell} page={page} navigate={go} onBack={() => {setQuery(''); go('workshops');}}>
    <header className="topbar"><span><FlaskConical size={16}/> FPL <i>/</i> 设计预览</span>
      <button className="mode" aria-label={theme === 'light' ? '切换深色' : '切换浅色'} onClick={() => setTheme(theme === 'light' ? 'dark' : 'light')}>{theme === 'light' ? <Moon/> : <Sun/>}</button></header>
    <section className="content"><div className="heading"><h1>{page === 'workshops' ? '工坊目录' : page === 'saved' ? '我的收藏' : page === 'components' ? '组件展示' : '外观'}</h1>
    {(page === 'workshops' || page === 'saved') && <label className="search"><Search size={17}/><input aria-label="搜索工坊" type="search" placeholder="搜索工坊" value={query} onChange={e => setQuery(e.target.value)}/></label>}</div>
    {page === 'components' ? <ComponentGallery component={component}/>
    : page === 'appearance' ? <fieldset className="settings"><legend>界面主题</legend>{[['light','浅色'],['dark','深色']].map(([id,label]) => <label key={id}><input type="radio" name="theme" checked={theme===id} onChange={() => setTheme(id)}/>{label}</label>)}</fieldset>
    : items.length ? <div className="gallery">{items.map(work => <WorkshopCard key={work[0]} work={work} saved={saved.includes(work[0])} onToggle={toggle}/>)}</div> : <div className="empty"><Archive/><p>{query ? '没有匹配的工坊' : '还没有收藏的工坊'}</p><button onClick={() => {setQuery('');go('workshops');}}>查看全部工坊</button></div>}</section>
  </WorkshopShell>;
}
createRoot(document.getElementById('root')).render(<Preview/>);
