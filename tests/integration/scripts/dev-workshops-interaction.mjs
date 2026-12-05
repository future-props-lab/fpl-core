/** Native focus bridge for the Visual Workshop's public interaction protocol. */
export function startDesktopInteractions({getWindow,backend,secret}) {
  let stopped=false, timer;
  const headers={'x-fpl-control':secret,'Content-Type':'application/json'};
  async function poll(){
    try {
      const response=await fetch(backend+'/__desktop/interaction',{headers,signal:AbortSignal.timeout(3000)});
      if(!response.ok)return;
      const command=await response.json();
      if(command.status!=='queued')return;
      let error=false;
      try {
        const window=getWindow();
        if(!window || window.isDestroyed())throw Error('Window unavailable');
        if(window.isMinimized())window.restore();
        window.show();window.focus();
        const current=new URL(window.webContents.getURL());
        let path;
        if(command.project_id && /^[\w-]{1,128}$/.test(command.project_id))path='/apps/visual-workshop/projects/'+encodeURIComponent(command.project_id)+'/canvas';
        else if(command.kind==='pick'&&!current.pathname.startsWith('/apps/visual-workshop'))path='/apps/visual-workshop';
        if(path && current.pathname!==path) {
          // BrowserWindow honours the application's beforeunload protection.
          await window.loadURL(new URL(path,current.origin).href);
        }
      } catch {error=true;}
      await fetch(backend+'/__desktop/interaction',{method:'POST',headers,body:JSON.stringify({id:command.id,error}),signal:AbortSignal.timeout(3000)});
    } catch { /* Backend hot reloads temporarily disconnect the shell. */ }
    finally {if(!stopped)timer=setTimeout(poll,750);}
  }
  void poll();
  return ()=>{stopped=true;clearTimeout(timer);};
}
