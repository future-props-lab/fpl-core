import React, {useState} from 'react';
import {Bookmark, FolderOpen, Images, LayoutGrid, Library, PanelLeft, PanelsTopLeft} from 'lucide-react';
import {ResponsiveSidebarProvider, ResponsiveSidebarPanel, WorkshopSidebar, WorkshopNavigation} from '@fpl/layout';
import {ProductFilePicker} from '@fpl/file-picker';
import {WorkshopCard, works} from './WorkshopCard';
import {sampleLibrary} from './sampleLibrary';

const specimens = [
  {id: 'sidebar', name: '侧栏', icon: PanelLeft, entry: '@fpl/layout',
    context: '应用提供导航项和当前页，折叠与窄屏图标栏由组件处理。'},
  {id: 'card', name: '工坊卡片', icon: PanelsTopLeft, entry: '预览内组件 · WorkshopCard',
    context: '目录与这里共用同一卡片。应用传入封面、文案、收藏状态与回调，目前是独立包的候选。'},
  {id: 'picker', name: '文件选择器', icon: FolderOpen, entry: '@fpl/file-picker',
    context: '应用通过适配器提供文件列表，并接收选用结果。本例使用只读示例素材。'},
];

export function resolveComponent(id) {
  return specimens.find(item => item.id === id)?.id ?? 'sidebar';
}

const destinations = [
  {id: 'library', label: '素材库', icon: Library, description: '图像、参考与制作素材'},
  {id: 'boards', label: '分镜', icon: LayoutGrid, description: '镜头与画面编排'},
  {id: 'favorites', label: '已收藏', icon: Bookmark, description: '收藏的项目素材'},
];

function SidebarDemo() {
  const [active, setActive] = useState(destinations[0]);
  return <ResponsiveSidebarProvider label="示例侧栏" routeKey={active.id} collapsible storageKey="fpl-preview-specimen-sidebar">
    <div className="specimen-sidebar">
      <ResponsiveSidebarPanel>
        <WorkshopSidebar name="视觉创作" subtitle="示例工坊" brand={<Images/>} label="示例侧栏">
          <WorkshopNavigation label="示例导航" items={destinations.map(item => ({
            id: item.id, label: item.label, icon: <item.icon/>, active: active.id === item.id, onSelect: () => setActive(item),
          }))}/>
        </WorkshopSidebar>
      </ResponsiveSidebarPanel>
      <div className="specimen-destination" aria-live="polite">
        <active.icon size={28}/><strong>{active.label}</strong><span>{active.description}</span>
      </div>
    </div>
  </ResponsiveSidebarProvider>;
}

function CardDemo() {
  const [saved, setSaved] = useState(false);
  return <div className="specimen-card">
    <WorkshopCard work={works[0]} saved={saved} onToggle={() => setSaved(value => !value)}/>
  </div>;
}

function PickerDemo() {
  const [selected, setSelected] = useState([]);
  return <div className="specimen-picker">
    <ProductFilePicker adapter={sampleLibrary} projectId="visual" multiple label="打开文件选择器" onSelect={setSelected}/>
    <div role="status">{selected.length ? <><strong>已选素材</strong><ul>{selected.map(item => <li key={item.key}>{item.name}</li>)}</ul></> : '尚未选用素材'}</div>
  </div>;
}

export function ComponentGallery({component}) {
  const specimen = specimens.find(item => item.id === component) ?? specimens[0];
  return <>
    <nav className="specimen-nav" aria-label="选择展示组件">
      {specimens.map(item => <a key={item.id} href={'#components/' + item.id}
        aria-current={item.id === specimen.id ? 'page' : undefined}><item.icon size={17}/>{item.name}</a>)}
    </nav>
    <section className="specimen" aria-labelledby="specimen-name">
      <header><div><h2 id="specimen-name">{specimen.name}</h2><code>{specimen.entry}</code></div>
        <p>{specimen.context}</p></header>
      <div className="specimen-stage">
        {specimen.id === 'sidebar' && <SidebarDemo/>}
        {specimen.id === 'card' && <CardDemo/>}
        {specimen.id === 'picker' && <PickerDemo/>}
      </div>
      <footer>{specimen.id === 'picker' ? '依赖 React、React DOM、TanStack Query 和 @fpl/editor-session。' :
        specimen.id === 'card' ? '依赖 React、Lucide 图标和预览样式。此处的收藏只在样例中生效。' :
        '依赖 React 与布局包样式，此处配合 @fpl/theme 展示。'}</footer>
    </section>
  </>;
}
