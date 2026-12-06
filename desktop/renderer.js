const api=window.fplApplications;
async function refresh(){
  try {
    const s=await api.status(), busy=s.operating||s.connecting||s.downloading||['installing','saving','stopping','uninstalling'].includes(s.phase);
    document.querySelector('#state').textContent=s.step;
    for(const id of ['install','cancel','authorize','finishAuthorization','open','import','uninstall']) {
      const shown={install:!s.installed&&!busy,cancel:s.downloading||s.phase==='installing',authorize:s.installed&&!busy,finishAuthorization:s.awaitingApproval,open:s.installed&&s.authorized&&!busy,import:s.installed&&s.authorized&&!busy,uninstall:s.installed&&!busy}[id];
      document.getElementById(id).hidden=!shown;
    }
  }catch(e){document.querySelector('#error').textContent=e.message;}
}
for(const id of ['install','cancel','open','core','authorize','finishAuthorization','import','uninstall'])document.getElementById(id).onclick=async()=>{
  document.querySelector('#error').textContent='';
  try{await api[id]();}catch(e){document.querySelector('#error').textContent=e.message;}
  await refresh();
};
void refresh();setInterval(()=>void refresh(),2000);
