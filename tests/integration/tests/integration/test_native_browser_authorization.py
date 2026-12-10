"""Current per-application local authorization; no standalone Core or global pairing."""
from pathlib import Path
import http.client,json,sys
from urllib.parse import urlsplit,parse_qs
import pytest
ROOT=Path(__file__).resolve().parents[2];sys.path.insert(0,str(ROOT/'scripts'))
from go_page_fixture import Fixture,APPS
@pytest.mark.parametrize('application',list(APPS))
@pytest.mark.twp('native-authorization.existing-account')
def test_native_browser_authorization(application,twp_evidence):
 f=Fixture(applications=[application])
 try:
  f.prepare();app=f.apps[application];origin=app['origin'];cookies={}
  login,_=f.request(origin,cookies,'POST','/v1/app/login',{})
  state=parse_qs(urlsplit(login['url']).query)['state'][0]
  connection=http.client.HTTPConnection('127.0.0.1',urlsplit(origin).port,timeout=10)
  connection.request('POST','/v1/app/local-session',json.dumps({'state':state}),{'Origin':'http://127.0.0.1:1','Content-Type':'application/json','Cookie':'; '.join(k+'='+v for k,v in cookies.items())})
  response=connection.getresponse();assert response.status==403;response.read();connection.close()
  f.request(origin,cookies,'POST','/v1/app/local-session',{'state':state})
  current,_=f.request(origin,cookies,'GET','/v1/auth/me');expected,_=f.request(origin,app['cookies'],'GET','/v1/auth/me');assert current==expected
  assert not any(name=='core_session' for name in cookies)
  twp_evidence.step('Current application authorization','Foreign Origin denied; explicit local challenge retains this application account.')
 finally:f.close()
