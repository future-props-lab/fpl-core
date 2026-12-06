const {contextBridge,ipcRenderer} = require('electron');
contextBridge.exposeInMainWorld('fplApplications', Object.freeze({
  status:()=>ipcRenderer.invoke('fpl-applications','status'),
  install:()=>ipcRenderer.invoke('fpl-applications','install'),
  cancel:()=>ipcRenderer.invoke('fpl-applications','cancel'),
  uninstall:()=>ipcRenderer.invoke('fpl-applications','uninstall'),
  import:()=>ipcRenderer.invoke('fpl-applications','import'),
  open:()=>ipcRenderer.invoke('fpl-applications','open'),
  core:()=>ipcRenderer.invoke('fpl-applications','core'),
  authorize:()=>ipcRenderer.invoke('fpl-applications','authorize'),
  finishAuthorization:()=>ipcRenderer.invoke('fpl-applications','finishAuthorization'),
}));
