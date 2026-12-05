import React, {useEffect, useState} from 'react';
import {createRoot} from 'react-dom/client';
import {Archive, Bookmark, FlaskConical, Layers, Moon, Palette, Search, Sun} from 'lucide-react';
import {WorkshopShell} from '@fpl/layout';
import '@fpl/theme/tokens.css';
import '@fpl/layout/style.css';
import './style.css';

const works = [
  ['visual-workshop', '视觉创作', '从角色设定到分镜，组织画布上的镜头。'],
  ['video-editor', '视频剪辑', '在多轨时间线上编排画面与声音。'],
  ['presentation-workshop', '演示', '编辑幻灯片、排版与演示素材。'],
  ['thought-workshop', '思绪', '把笔记、文档和修订收进知识库。'],
  ['galgame-workshop', 'Galgame', '编排角色对白、剧情与叙事分支。'],
  ['audio-annotation', '录音标注', '切分录音，校对转录与说话人。'],
];
const tabs = [
  {page: 'workshops', label: '全部工坊', icon: Layers},
  {page: 'saved', label: '收藏', icon: Bookmark},
  {page: 'appearance', label: '外观', icon: Palette},
];
const shell = {
  definition: {id: 'design-preview', name: '未来道具研究所', icon: FlaskConical},
  shellConfig: {subtitle: 'Future Props Lab', navigation: tabs.map(t => ({...t, activePages: [t.page]}))},
};
function route() {
  const hash = location.hash.slice(1);
  return tabs.some(t => t.page === hash) ? hash : 'workshops';
}
function getSaved() {
  try { const value = JSON.parse(localStorage.getItem('fpl-preview-saved')); return Array.isArray(value) ? value : []; }
  catch { return []; }
}
function Preview() {
  const [page, setPage] = useState(route);
  const [query, setQuery] = useState('');
  const [saved, setSaved] = useState(getSaved);
  const [theme, setTheme] = useState(() => localStorage.getItem('fpl-preview-theme') === 'dark' ? 'dark' : 'light');
  useEffect(() => {
    const changed = () => { setPage(route()); setQuery(''); };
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
    <section className="content"><div className="heading"><h1>{page === 'workshops' ? '工坊目录' : page === 'saved' ? '我的收藏' : '外观'}</h1>
    {page !== 'appearance' && <label className="search"><Search size={17}/><input aria-label="搜索工坊" type="search" placeholder="搜索工坊" value={query} onChange={e => setQuery(e.target.value)}/></label>}</div>
    {page === 'appearance' ? <fieldset className="settings"><legend>界面主题</legend>{[['light','浅色'],['dark','深色']].map(([id,label]) => <label key={id}><input type="radio" name="theme" checked={theme===id} onChange={() => setTheme(id)}/>{label}</label>)}</fieldset>
    : items.length ? <div className="gallery">{items.map(([id,name,desc]) => <article key={id} className="cover-card">
      <img src={'./covers/'+id+'.webp'} alt="" width="480" height="270"/>
      <div className="card-title"><h2>{name}</h2><button className="save" aria-label={(saved.includes(id) ? '取消收藏' : '收藏')+name} aria-pressed={saved.includes(id)} onClick={() => toggle(id)}><Bookmark size={18}/></button></div><p>{desc}</p>
    </article>)}</div> : <div className="empty"><Archive/><p>{query ? '没有匹配的工坊' : '还没有收藏的工坊'}</p><button onClick={() => {setQuery('');go('workshops');}}>查看全部工坊</button></div>}</section>
  </WorkshopShell>;
}
createRoot(document.getElementById('root')).render(<Preview/>);
