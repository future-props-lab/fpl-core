import {test} from 'node:test';
import assert from 'node:assert/strict';
import {desktopCookieDetails,installDesktopSession} from '../scripts/dev-workshops-session.mjs';

const origin='http://127.0.0.1:19760';
const headers=['product_session=launch; HttpOnly; Max-Age=2592000; Path=/; SameSite=strict',
  'product_csrf=csrf; Max-Age=2592000; Path=/; SameSite=strict'];

test('desktop handoff keeps the thirty-day lifetime and cookie protection',()=>{
  const [session,csrf]=desktopCookieDetails(headers,origin,1000);
  assert.deepEqual(session,{url:origin,name:'product_session',value:'launch',path:'/',httpOnly:true,sameSite:'strict',expirationDate:2593000});
  assert.equal(csrf.httpOnly,false);
  assert.equal(csrf.expirationDate,session.expirationDate);
});

for(const current of [null,'owner','other-account']){
  test(`desktop startup handles existing identity ${current}`,async()=>{
    const written=[];
    const session={cookies:{get:async()=>[{name:'product_session',value:'old',httpOnly:true}],set:async value=>written.push(value)}};
    const changed=await installDesktopSession({session,origin,headers,readIdentity:async cookie=>cookie.includes('=old')?current:'owner'});
    assert.equal(changed,current!=='other-account');
    assert.equal(written.length,current==='other-account'?0:2);
  });
}

test('an unavailable identity service never overwrites an existing login',async()=>{
  const written=[];
  const session={cookies:{get:async()=>[{name:'product_session',value:'old',httpOnly:true}],set:async value=>written.push(value)}};
  await assert.rejects(installDesktopSession({session,origin,headers,readIdentity:async()=>{throw Error('unavailable');}}),/unavailable/);
  assert.deepEqual(written,[]);
});

test('a new desktop receives its launch session before loading the page',async()=>{
  const written=[];
  const session={cookies:{get:async()=>[],set:async value=>written.push(value)}};
  assert(await installDesktopSession({session,origin,headers,readIdentity:async()=>{throw Error('no previous identity');}}));
  assert.deepEqual(written.map(cookie=>cookie.name),['product_session','product_csrf']);
});
