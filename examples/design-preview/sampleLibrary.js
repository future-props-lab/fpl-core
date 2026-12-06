const covers = [
  ['visual-workshop', '视觉工坊封面.webp', 473694],
  ['video-editor', '剪辑工坊封面.webp', 442226],
  ['thought-workshop', '思绪工坊封面.webp', 487314],
];

const files = covers.map(([id, name, size]) => ({
  key: id, id, name, size, type: 'file', source: 'core', mimeType: 'image/webp',
  kind: 'image', contentUrl: './covers/' + id + '.webp',
}));

export const sampleLibrary = {
  id: 'fpl-design-preview-sample-library',
  projects: async () => [{id: 'visual', title: '视觉创作'}, {id: 'editing', title: '视频剪辑'}],
  browse: async ({projectId}) => ({
    items: projectId === 'visual' ? [files[0]] : projectId === 'editing' ? [files[1]] : files,
    breadcrumbs: [],
  }),
  request: (path, init) => fetch(path, init),
  upload: async () => { throw new Error('示例文件库为只读。'); },
};
