import React from 'react';
import {Bookmark} from 'lucide-react';

export const works = [
  ['visual-workshop', '视觉创作', '从角色设定到分镜，组织画布上的镜头。'],
  ['video-editor', '视频剪辑', '在多轨时间线上编排画面与声音。'],
  ['presentation-workshop', '演示', '编辑幻灯片、排版与演示素材。'],
  ['thought-workshop', '思绪', '把笔记、文档和修订收进知识库。'],
  ['galgame-workshop', 'Galgame', '编排角色对白、剧情与叙事分支。'],
  ['audio-annotation', '录音标注', '切分录音，校对转录与说话人。'],
];

export function WorkshopCard({work: [id, name, description], saved, onToggle}) {
  return <article className="cover-card">
    <img src={'./covers/' + id + '.webp'} alt="" width="480" height="270"/>
    <div className="card-title">
      <h2>{name}</h2>
      <button type="button" className="save" aria-label={(saved ? '取消收藏' : '收藏') + name}
        aria-pressed={saved} onClick={() => onToggle(id)}><Bookmark size={18}/></button>
    </div>
    <p>{description}</p>
  </article>;
}
